package lsp

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"
)

const maxTimeouts = 3 // In a row, and the server is taken for stuck and killed.

// Variables, so that tests needn't wait.
var (
	startTimeout   = 60 * time.Second // The first start of gopls can load a whole module.
	requestTimeout = 30 * time.Second
	exitWait       = time.Second // How long a server gets to leave after shutdown, before it's killed.
)

// ErrNotInstalled means the server's command isn't on the PATH.
var ErrNotInstalled = errors.New("not installed")

// Client talks to one running server. Its methods can be called from any goroutine.
type Client struct {
	Server Server
	Root   string

	cmd    *exec.Cmd
	out    chan []byte // Messages to write, in order, so didChange can't pass the request after it.
	dead   chan struct{}
	gone   chan struct{} // Closed when the process has exited.
	mu     sync.Mutex
	syncMu sync.Mutex
	err    error // Why it died, once dead is closed.
	next   int64
	wait   map[int64]chan reply
	docs   map[string]docState
	stuck  int

	// From the server's answer to initialize. Set before Start returns, and read only after.
	Triggers    string // Characters that open completion, such as "." and "/".
	SigTriggers string // Characters that show a call's parameters, such as "(" and ",".
	resolves    bool   // It fills in completion items on completionItem/resolve.

	settings    map[string]any
	diagnostics func(path string, ds []Diagnostic) // Called on the reading goroutine.
}

type docState struct {
	version int
	sum     [sha256.Size]byte
}

type reply struct {
	result json.RawMessage
	err    error
}

// message is any JSON-RPC message: a request has a method and an ID, a notification only a method,
// and a response an ID and a result or an error.
type message struct {
	ID     *json.RawMessage `json:"id,omitempty"`
	Method string           `json:"method,omitempty"`
	Params json.RawMessage  `json:"params,omitempty"`
	Result json.RawMessage  `json:"result,omitempty"`
	Error  *RPCError        `json:"error,omitempty"`
}

// RPCError is an error the server answered with.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *RPCError) Error() string { return fmt.Sprintf("%s (code %d)", e.Message, e.Code) }

// Start runs the server in root and completes the handshake. It blocks until the server answers, so
// it must not run on the UI goroutine. Closing abort (which may be nil) stops the server and ends
// the wait, as the app does when it quits.
func Start(srv Server, root string, abort <-chan struct{}) (*Client, error) {
	path, err := exec.LookPath(srv.Command)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", srv.Command, ErrNotInstalled)
	}
	// The path and arguments are fixed, and there's no shell. Stderr goes to the null device, which
	// drains it so that a chatty server can't block, and it's never shown.
	cmd := exec.Command(path, srv.Args...)
	cmd.Dir = root
	prepare(cmd)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	c := &Client{
		Server: srv, Root: root, cmd: cmd,
		out: make(chan []byte, 64), dead: make(chan struct{}), gone: make(chan struct{}),
		wait: map[int64]chan reply{}, docs: map[string]docState{}, settings: settingsFor(srv, root),
	}
	go func() {
		cmd.Wait() //nolint:errcheck // Only that it ended matters.
		close(c.gone)
		c.fail(errors.New("the server exited"))
	}()
	go c.writeLoop(in)
	go c.readLoop(bufio.NewReader(stdout))
	go func() {
		select {
		case <-abort:
			c.fail(errors.New("LazyCode is closing"))
		case <-c.dead:
		}
	}()
	if err := c.handshake(); err != nil {
		c.kill()
		return nil, fmt.Errorf("%s didn't start: %w", srv.Name, err)
	}
	return c, nil
}

func (c *Client) handshake() error {
	uri := FileURI(c.Root)
	params := map[string]any{
		"processId":        os.Getpid(),
		"rootUri":          uri,
		"clientInfo":       map[string]string{"name": "LazyCode"},
		"workspaceFolders": []map[string]string{{"uri": uri, "name": baseName(c.Root)}},
		"capabilities": map[string]any{
			"general": map[string]any{"positionEncodings": []string{"utf-16"}},
			"textDocument": map[string]any{
				"synchronization": map[string]any{},
				"definition":      map[string]any{"linkSupport": true},
				"completion": map[string]any{"contextSupport": true, "completionItem": map[string]any{
					"snippetSupport": true, "insertReplaceSupport": true,
					"resolveSupport":      map[string]any{"properties": []string{"additionalTextEdits", "detail", "documentation"}},
					"documentationFormat": []string{"markdown", "plaintext"}}},
				"signatureHelp": map[string]any{"signatureInformation": map[string]any{
					"documentationFormat":  []string{"markdown", "plaintext"},
					"parameterInformation": map[string]any{"labelOffsetSupport": true}, "activeParameterSupport": true}},
				"rename":             map[string]any{},
				"formatting":         map[string]any{},
				"publishDiagnostics": map[string]any{},
				"hover":              map[string]any{"contentFormat": []string{"markdown", "plaintext"}},
			},
			// documentChanges, and no resource operations: renaming a file is refused, so none are asked for.
			"workspace": map[string]any{"workspaceEdit": map[string]any{"documentChanges": true}, "workspaceFolders": true, "configuration": true},
		},
	}
	if c.Server.InitOptions != nil {
		params["initializationOptions"] = c.Server.InitOptions
	}
	raw, err := c.call("initialize", params, startTimeout)
	if err != nil {
		return err
	}
	var init struct {
		Capabilities struct {
			CompletionProvider *struct {
				TriggerCharacters []string `json:"triggerCharacters"`
				ResolveProvider   bool     `json:"resolveProvider"`
			} `json:"completionProvider"`
			SignatureHelpProvider *struct {
				TriggerCharacters []string `json:"triggerCharacters"`
			} `json:"signatureHelpProvider"`
		} `json:"capabilities"`
	}
	if json.Unmarshal(raw, &init) == nil && init.Capabilities.CompletionProvider != nil {
		cp := init.Capabilities.CompletionProvider
		c.Triggers, c.resolves = strings.Join(cp.TriggerCharacters, ""), cp.ResolveProvider
	}
	if sp := init.Capabilities.SignatureHelpProvider; sp != nil {
		c.SigTriggers = strings.Join(sp.TriggerCharacters, "")
	}
	if err := c.notify("initialized", map[string]any{}); err != nil {
		return err
	}
	if c.settings == nil {
		return nil
	}
	return c.notify("workspace/didChangeConfiguration", map[string]any{"settings": c.settings}) // Some servers only read them then.
}

func baseName(path string) string {
	for i := len(path) - 1; i >= 0; i-- {
		if path[i] == '/' || path[i] == '\\' {
			return path[i+1:]
		}
	}
	return path
}

// Dead is closed once the server has stopped or been given up on. Err says why.
func (c *Client) Dead() <-chan struct{} { return c.dead }

func (c *Client) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// fail marks the server dead, once, and stops it. Requests waiting for it return the error.
func (c *Client) fail(err error) {
	c.mu.Lock()
	select {
	case <-c.dead:
		c.mu.Unlock()
		return
	default:
	}
	c.err = err
	close(c.dead)
	c.mu.Unlock()
	c.kill()
}

// kill stops the server and what it started, unless it's already been reaped: its process group ID could
// have been given to something else by now.
func (c *Client) kill() {
	select {
	case <-c.gone:
	default:
		killTree(c.cmd)
	}
}

func (c *Client) writeLoop(in io.WriteCloser) {
	defer in.Close()
	for {
		select {
		case body := <-c.out:
			if err := writeFrame(in, body); err != nil {
				c.fail(fmt.Errorf("can't write to the server: %w", err))
				return
			}
		case <-c.dead:
			return
		}
	}
}

func (c *Client) readLoop(r *bufio.Reader) {
	for {
		body, err := readFrame(r)
		if err != nil {
			c.fail(fmt.Errorf("the server's output broke: %w", err))
			return
		}
		var m message
		if err := json.Unmarshal(body, &m); err != nil {
			c.fail(fmt.Errorf("the server sent bad JSON: %w", err))
			return
		}
		switch {
		case m.Method != "" && m.ID != nil:
			go c.answerRequest(m) // Writing can wait for the server to read, and reading mustn't.
		case m.Method == "textDocument/publishDiagnostics":
			c.publish(m.Params)
		case m.Method != "":
			// Notifications such as logs and progress aren't used.
		case m.ID != nil:
			var id int64
			if json.Unmarshal(*m.ID, &id) != nil {
				continue // Not an ID of ours.
			}
			c.mu.Lock()
			ch := c.wait[id]
			delete(c.wait, id)
			c.mu.Unlock()
			if ch != nil {
				r := reply{result: m.Result}
				if m.Error != nil {
					r.err = m.Error
				}
				ch <- r
			}
		}
	}
}

// answerRequest replies to what the server asks of the client, so that it doesn't wait for us. Most
// get an empty answer; anything unknown is "method not found".
func (c *Client) answerRequest(m message) {
	var result any
	switch m.Method {
	case "workspace/configuration":
		var p struct{ Items []struct{ Section string } }
		json.Unmarshal(m.Params, &p) //nolint:errcheck // No items gives an empty list.
		answers := make([]any, len(p.Items))
		for i, it := range p.Items {
			answers[i] = section(c.settings, it.Section)
		}
		result = answers
	case "workspace/workspaceFolders":
		result = []map[string]string{{"uri": FileURI(c.Root), "name": baseName(c.Root)}}
	case "workspace/applyEdit":
		result = map[string]bool{"applied": false} // Edits come only from requests LazyCode made.
	case "client/registerCapability", "client/unregisterCapability", "window/workDoneProgress/create",
		"window/showMessageRequest", "window/showDocument", "workspace/semanticTokens/refresh",
		"workspace/inlayHint/refresh", "workspace/codeLens/refresh", "workspace/diagnostic/refresh":
		result = nil
	default:
		c.send(response{ID: m.ID, Error: &RPCError{Code: -32601, Message: "method not found"}})
		return
	}
	c.send(response{ID: m.ID, Result: result})
}

type response struct {
	JSONRPC string           `json:"jsonrpc"`
	ID      *json.RawMessage `json:"id"`
	Result  any              `json:"result"`
	Error   *RPCError        `json:"error,omitempty"`
}

func (c *Client) send(v any) error {
	var body []byte
	var err error
	if r, ok := v.(response); ok {
		r.JSONRPC = "2.0"
		body, err = json.Marshal(r)
	} else {
		body, err = json.Marshal(v)
	}
	if err != nil {
		return err
	}
	select {
	case <-c.dead:
		return c.Err() // Checked first: with room in the queue, both cases below could be ready.
	default:
	}
	select {
	case c.out <- body:
		return nil
	case <-c.dead:
		return c.Err()
	case <-time.After(requestTimeout):
		return errors.New("the server isn't reading")
	}
}

func (c *Client) notify(method string, params any) error {
	return c.send(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

// call sends a request and waits for its answer.
func (c *Client) call(method string, params any, timeout time.Duration) (json.RawMessage, error) {
	ch := make(chan reply, 1)
	c.mu.Lock()
	select {
	case <-c.dead:
		c.mu.Unlock()
		return nil, c.Err()
	default:
	}
	c.next++
	id := c.next
	c.wait[id] = ch
	c.mu.Unlock()
	forget := func() {
		c.mu.Lock()
		delete(c.wait, id)
		c.mu.Unlock()
	}
	if err := c.send(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		forget()
		return nil, err
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case r := <-ch:
		c.mu.Lock()
		c.stuck = 0
		c.mu.Unlock()
		return r.result, r.err
	case <-c.dead:
		return nil, c.Err()
	case <-timer.C:
		forget()
		c.notify("$/cancelRequest", map[string]int64{"id": id}) //nolint:errcheck // Best effort.
		c.mu.Lock()
		c.stuck++
		giveUp := c.stuck >= maxTimeouts
		c.mu.Unlock()
		if giveUp {
			c.fail(errors.New("the server stopped answering"))
		}
		return nil, fmt.Errorf("%s didn't answer %s in time", c.Server.Name, method)
	}
}

// Sync tells the server the current text of a file: it opens it the first time, and after that
// sends the whole text again if it changed (full sync, no change tracking). It runs before each
// request, so the server answers for the same text the editor sent.
func (c *Client) Sync(path, languageID string, text []byte) error {
	c.syncMu.Lock() // One at a time, so that versions reach the server in order.
	defer c.syncMu.Unlock()
	uri := FileURI(path)
	sum := sha256.Sum256(text)
	c.mu.Lock()
	d, open := c.docs[uri]
	if open && d.sum == sum {
		c.mu.Unlock()
		return nil
	}
	d.version++
	d.sum = sum
	c.docs[uri] = d
	c.mu.Unlock()
	// A text that isn't UTF-8 is sent with U+FFFD for the bad bytes, as JSON does.
	if !open {
		return c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{
			"uri": uri, "languageId": languageID, "version": d.version, "text": string(text)}})
	}
	return c.notify("textDocument/didChange", map[string]any{
		"textDocument":   map[string]any{"uri": uri, "version": d.version},
		"contentChanges": []map[string]string{{"text": string(text)}},
	})
}

// CloseDoc tells the server a file is no longer open.
func (c *Client) CloseDoc(path string) {
	uri := FileURI(path)
	c.mu.Lock()
	_, open := c.docs[uri]
	delete(c.docs, uri)
	c.mu.Unlock()
	if open {
		c.notify("textDocument/didClose", map[string]any{"textDocument": map[string]string{"uri": uri}}) //nolint:errcheck // Best effort.
	}
}

// OpenDocs returns the paths of the files the server has been told about.
func (c *Client) OpenDocs() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var paths []string
	for uri := range c.docs {
		if p, err := PathOf(uri); err == nil {
			paths = append(paths, p)
		}
	}
	return paths
}

// Shutdown asks the server to stop, and kills it, and anything it started, if it doesn't leave soon.
// It returns once the process is gone.
func (c *Client) Shutdown() {
	select {
	case <-c.dead:
	default:
		c.call("shutdown", nil, exitWait) //nolint:errcheck // Killed below if it doesn't go.
		c.notify("exit", nil)             //nolint:errcheck // As above.
	}
	select {
	case <-c.gone:
	case <-time.After(exitWait):
	}
	c.fail(errors.New("shut down")) // Kills it, and anything it started, if it's still there.
	<-c.gone
}

// Location is a place in a file, with the path decoded.
type Location struct {
	Path  string
	Range Range
}

// Definition returns where the symbol at pos is defined. The server may answer with a Location, a
// list of them, a list of LocationLinks, or null: all become a list, empty for null.
func (c *Client) Definition(path string, pos Position) ([]Location, error) {
	raw, err := c.call("textDocument/definition", map[string]any{
		"textDocument": map[string]string{"uri": FileURI(path)}, "position": pos}, requestTimeout)
	if err != nil {
		return nil, err
	}
	return parseLocations(raw)
}

func parseLocations(raw json.RawMessage) ([]Location, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	if raw[0] == '{' {
		raw = append(append([]byte{'['}, raw...), ']')
	}
	// A Location has uri and range. A LocationLink has targetUri and targetSelectionRange.
	var items []struct {
		URI                  string `json:"uri"`
		Range                Range  `json:"range"`
		TargetURI            string `json:"targetUri"`
		TargetSelectionRange Range  `json:"targetSelectionRange"`
	}
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("unexpected definition answer: %w", err)
	}
	var out []Location
	for _, it := range items {
		uri, r := it.URI, it.Range
		if it.TargetURI != "" {
			uri, r = it.TargetURI, it.TargetSelectionRange
		}
		path, err := PathOf(uri)
		if err != nil {
			continue // Not a file we can open, such as a jar: URI.
		}
		out = append(out, Location{path, r})
	}
	return out, nil
}

// TextEdit replaces a range with text.
type TextEdit struct {
	Range   Range  `json:"range"`
	NewText string `json:"newText"`
}

// ErrFileOperation means a rename also wants to create, rename or delete files, which LazyCode
// doesn't do, and it applies nothing rather than part of it.
var ErrFileOperation = errors.New("it wants to create, rename or delete files too")

// Rename returns the edits that rename the symbol at pos, by path.
func (c *Client) Rename(path string, pos Position, name string) (map[string][]TextEdit, error) {
	raw, err := c.call("textDocument/rename", map[string]any{
		"textDocument": map[string]string{"uri": FileURI(path)}, "position": pos, "newName": name}, requestTimeout)
	if err != nil {
		return nil, err
	}
	return parseWorkspaceEdit(raw)
}

func parseWorkspaceEdit(raw json.RawMessage) (map[string][]TextEdit, error) {
	if s := bytes.TrimSpace(raw); len(s) == 0 || string(s) == "null" {
		return nil, nil
	}
	var we struct {
		Changes         map[string][]TextEdit `json:"changes"`
		DocumentChanges []json.RawMessage     `json:"documentChanges"`
	}
	if err := json.Unmarshal(raw, &we); err != nil {
		return nil, fmt.Errorf("unexpected rename answer: %w", err)
	}
	edits := map[string][]TextEdit{}
	add := func(uri string, list []TextEdit) error {
		path, err := PathOf(uri)
		if err != nil {
			return err
		}
		edits[path] = append(edits[path], list...)
		return nil
	}
	for uri, list := range we.Changes {
		if err := add(uri, list); err != nil {
			return nil, err
		}
	}
	for _, change := range we.DocumentChanges {
		var c struct {
			Kind         string `json:"kind"`
			TextDocument struct {
				URI string `json:"uri"`
			} `json:"textDocument"`
			Edits []TextEdit `json:"edits"`
		}
		if err := json.Unmarshal(change, &c); err != nil {
			return nil, fmt.Errorf("unexpected rename answer: %w", err)
		}
		if c.Kind != "" { // create, rename and delete name a kind. An edit to a document doesn't.
			return nil, ErrFileOperation
		}
		if err := add(c.TextDocument.URI, c.Edits); err != nil {
			return nil, err
		}
	}
	return edits, nil
}

// Format returns the edits that format a whole file.
func (c *Client) Format(path string, tabSize int, spaces bool) ([]TextEdit, error) {
	raw, err := c.call("textDocument/formatting", map[string]any{
		"textDocument": map[string]string{"uri": FileURI(path)},
		"options":      map[string]any{"tabSize": tabSize, "insertSpaces": spaces},
	}, requestTimeout)
	if err != nil {
		return nil, err
	}
	if s := bytes.TrimSpace(raw); len(s) == 0 || string(s) == "null" {
		return nil, nil
	}
	var edits []TextEdit
	if err := json.Unmarshal(raw, &edits); err != nil {
		return nil, fmt.Errorf("unexpected format answer: %w", err)
	}
	return edits, nil
}

// CompletionItem is one suggestion. Text is what replaces the word being typed, or Range when the
// server names what it replaces; Snippet says it holds $1 and ${2:name} placeholders. Edits are
// other changes it brings, such as an import, against the text the server was asked about.
type CompletionItem struct {
	Label, Detail, Text string
	Doc                 string // Documentation, as markdown.
	Filter              string // What typing is matched against: the filterText, else the label.
	Kind                int    // CompletionItemKind, 0 if not given.
	Snippet             bool
	Range               *Range
	Edits               []TextEdit
	Resolved            bool // Nothing more to ask the server for.
	sortText            string
	raw                 json.RawMessage
}

// Completion triggers say why completion was asked for.
const (
	Invoked    = 1 // Typing a word, or asked for by key.
	Triggered  = 2 // A trigger character was typed.
	Incomplete = 3 // Typing on, after an answer that said it was incomplete.
)

// Completion returns what the server suggests at pos, in the server's order, and whether typing on
// should ask again, as the list is incomplete. trigger is the character typed for Triggered.
func (c *Client) Completion(path string, pos Position, kind int, trigger string) ([]CompletionItem, bool, error) {
	ctx := map[string]any{"triggerKind": kind}
	if kind == Triggered {
		ctx["triggerCharacter"] = trigger
	}
	raw, err := c.call("textDocument/completion", map[string]any{
		"textDocument": map[string]string{"uri": FileURI(path)}, "position": pos, "context": ctx}, requestTimeout)
	if err != nil {
		return nil, false, err
	}
	return parseCompletion(raw, c.resolves)
}

// Resolve asks the server for the rest of an item, such as the import it needs. An item with
// nothing to ask comes back as it is.
func (c *Client) Resolve(item CompletionItem) (CompletionItem, error) {
	if item.Resolved {
		return item, nil
	}
	raw, err := c.call("completionItem/resolve", item.raw, requestTimeout)
	if err != nil {
		return item, err
	}
	var it rawItem
	if err := json.Unmarshal(raw, &it); err != nil {
		return item, fmt.Errorf("unexpected resolve answer: %w", err)
	}
	if len(it.AdditionalTextEdits) > 0 {
		item.Edits = it.AdditionalTextEdits
	}
	if it.Detail != "" {
		item.Detail = it.Detail
	}
	if doc := markup(it.Documentation); doc != "" {
		item.Doc = doc
	}
	item.Resolved = true
	return item, nil
}

type rawItem struct {
	Label               string          `json:"label"`
	Kind                int             `json:"kind"`
	Detail              string          `json:"detail"`
	Documentation       json.RawMessage `json:"documentation"`
	FilterText          string          `json:"filterText"`
	InsertText          string          `json:"insertText"`
	InsertTextFormat    int             `json:"insertTextFormat"`
	SortText            string          `json:"sortText"`
	TextEdit            json.RawMessage `json:"textEdit"`
	AdditionalTextEdits []TextEdit      `json:"additionalTextEdits"`
}

func parseCompletion(raw json.RawMessage, resolves bool) ([]CompletionItem, bool, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return nil, false, nil
	}
	var items []json.RawMessage
	incomplete := false
	if raw[0] == '{' { // A CompletionList.
		var list struct {
			IsIncomplete bool              `json:"isIncomplete"`
			Items        []json.RawMessage `json:"items"`
		}
		if err := json.Unmarshal(raw, &list); err != nil {
			return nil, false, fmt.Errorf("unexpected completion answer: %w", err)
		}
		items, incomplete = list.Items, list.IsIncomplete
	} else if err := json.Unmarshal(raw, &items); err != nil {
		return nil, false, fmt.Errorf("unexpected completion answer: %w", err)
	}
	out := make([]CompletionItem, 0, len(items))
	for _, r := range items {
		var it rawItem
		if json.Unmarshal(r, &it) != nil {
			continue // One odd item doesn't lose the rest.
		}
		x := CompletionItem{Label: it.Label, Detail: it.Detail, Doc: markup(it.Documentation), Kind: it.Kind, Text: it.Label, Filter: it.Label,
			Snippet: it.InsertTextFormat == 2, Edits: it.AdditionalTextEdits, sortText: it.SortText, raw: r,
			Resolved: !resolves || len(it.AdditionalTextEdits) > 0}
		if it.InsertText != "" {
			x.Text = it.InsertText
		}
		if it.FilterText != "" {
			x.Filter = it.FilterText
		}
		// A TextEdit has a range; an InsertReplaceEdit has two, and inserting is what VS Code does by default.
		var edit struct {
			NewText string `json:"newText"`
			Range   *Range `json:"range"`
			Insert  *Range `json:"insert"`
		}
		if len(it.TextEdit) > 0 && json.Unmarshal(it.TextEdit, &edit) == nil {
			x.Text, x.Range = edit.NewText, edit.Range
			if edit.Insert != nil {
				x.Range = edit.Insert
			}
		}
		if x.sortText == "" {
			x.sortText = it.Label
		}
		out = append(out, x)
	}
	slices.SortStableFunc(out, func(a, b CompletionItem) int { return strings.Compare(a.sortText, b.sortText) })
	return out, incomplete, nil
}

// markup is documentation as markdown: a string or a MarkupContent. Plain text is kept apart from
// markdown's meanings by a code block.
func markup(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return strings.TrimSpace(text)
	}
	var m struct{ Kind, Value string }
	if json.Unmarshal(raw, &m) != nil || strings.TrimSpace(m.Value) == "" {
		return ""
	}
	if m.Kind == "plaintext" {
		return "```\n" + strings.TrimSpace(m.Value) + "\n```"
	}
	return strings.TrimSpace(m.Value)
}

// Signature is the call the cursor is in, for parameter hints. Active is the byte range of the
// current parameter in Label, empty if none is.
type Signature struct {
	Label, Doc string
	Active     [2]int
	Count      int // How many signatures there are, as overloads.
}

// SignatureHelp returns the call around pos, or false outside one.
func (c *Client) SignatureHelp(path string, pos Position) (Signature, bool, error) {
	raw, err := c.call("textDocument/signatureHelp", map[string]any{
		"textDocument": map[string]string{"uri": FileURI(path)}, "position": pos}, requestTimeout)
	if err != nil {
		return Signature{}, false, err
	}
	return parseSignature(raw)
}

func parseSignature(raw json.RawMessage) (Signature, bool, error) {
	var help *struct {
		Signatures []struct {
			Label           string          `json:"label"`
			Documentation   json.RawMessage `json:"documentation"`
			ActiveParameter *int            `json:"activeParameter"`
			Parameters      []struct {
				Label json.RawMessage `json:"label"`
			} `json:"parameters"`
		} `json:"signatures"`
		ActiveSignature int `json:"activeSignature"`
		ActiveParameter int `json:"activeParameter"`
	}
	if err := json.Unmarshal(raw, &help); err != nil {
		return Signature{}, false, fmt.Errorf("unexpected signature help: %w", err)
	}
	if help == nil || len(help.Signatures) == 0 {
		return Signature{}, false, nil
	}
	sig := help.Signatures[max(0, min(help.ActiveSignature, len(help.Signatures)-1))]
	out := Signature{Label: sig.Label, Doc: markup(sig.Documentation), Count: len(help.Signatures)}
	active := help.ActiveParameter
	if sig.ActiveParameter != nil {
		active = *sig.ActiveParameter
	}
	if active >= 0 && active < len(sig.Parameters) {
		label := sig.Parameters[active].Label
		var name string
		var offsets [2]int
		switch {
		case json.Unmarshal(label, &name) == nil:
			open := max(0, strings.IndexByte(sig.Label, '(')) // A name is looked for among the parameters, not in the function's.
			if i := strings.Index(sig.Label[open:], name); i >= 0 && name != "" {
				out.Active = [2]int{open + i, open + i + len(name)}
			}
		case json.Unmarshal(label, &offsets) == nil: // UTF-16 offsets into the label.
			out.Active = [2]int{ColumnOffset([]byte(sig.Label), offsets[0]), ColumnOffset([]byte(sig.Label), offsets[1])}
		}
	}
	return out, true, nil
}

// section is the part of settings a dotted name such as "python.analysis" names, all of it for
// "", or nil.
func section(settings map[string]any, name string) any {
	if settings == nil {
		return nil
	}
	var at any = settings
	for _, part := range strings.Split(name, ".") {
		if part == "" {
			continue
		}
		m, ok := at.(map[string]any)
		if !ok {
			return nil
		}
		at = m[part]
	}
	return at
}

// Diagnostic is a problem the server found in a file. Severity is 1 for an error, 2 a warning, 3
// information and 4 a hint.
type Diagnostic struct {
	Range    Range  `json:"range"`
	Severity int    `json:"severity"`
	Message  string `json:"message"`
	Source   string `json:"source"`
}

// OnDiagnostics sets what's called with each file's problems, all of them each time, on the
// goroutine that reads from the server. Set it before opening files.
func (c *Client) OnDiagnostics(f func(path string, ds []Diagnostic)) {
	c.mu.Lock()
	c.diagnostics = f
	c.mu.Unlock()
}

func (c *Client) publish(params json.RawMessage) {
	var p struct {
		URI         string       `json:"uri"`
		Diagnostics []Diagnostic `json:"diagnostics"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	path, err := PathOf(p.URI)
	c.mu.Lock()
	f := c.diagnostics
	c.mu.Unlock()
	if err != nil || f == nil {
		return
	}
	for i := range p.Diagnostics {
		if p.Diagnostics[i].Severity == 0 {
			p.Diagnostics[i].Severity = 1 // Unsaid is an error, as VS Code takes it.
		}
	}
	f(path, p.Diagnostics)
}

// Hover returns what the server says about the symbol at pos, as markdown, or "".
func (c *Client) Hover(path string, pos Position) (string, error) {
	raw, err := c.call("textDocument/hover", map[string]any{
		"textDocument": map[string]string{"uri": FileURI(path)}, "position": pos}, requestTimeout)
	if err != nil {
		return "", err
	}
	var h *struct{ Contents json.RawMessage }
	if err := json.Unmarshal(raw, &h); err != nil {
		return "", fmt.Errorf("unexpected hover: %w", err)
	}
	if h == nil {
		return "", nil
	}
	return hoverText(h.Contents), nil
}

// hoverText reads a MarkupContent, a MarkedString or a list of MarkedStrings, where a MarkedString
// is markdown or a piece of code in a language.
func hoverText(raw json.RawMessage) string {
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) != nil {
		list = []json.RawMessage{raw}
	}
	var parts []string
	for _, r := range list {
		var code struct{ Language, Value string }
		if json.Unmarshal(r, &code) == nil && code.Language != "" {
			parts = append(parts, "```"+code.Language+"\n"+strings.TrimSpace(code.Value)+"\n```")
		} else if text := markup(r); text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n\n")
}
