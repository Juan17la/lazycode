package run

import (
	"errors"
	"net"
	"net/url"
	"os"
	"os/exec"
	"runtime"
)

// Browse opens a URL of this machine in the browser. It's given whole, as one argument, and nothing
// but a local http or https URL is opened.
func Browse(address string) error {
	u, err := url.Parse(address)
	if err != nil || !localHost(u) {
		return errors.New("that isn't an address on this machine")
	}
	if host := u.Hostname(); host == "0.0.0.0" || host == "::" { // Every address there is, which isn't one to go to.
		u.Host = "localhost"
		if port := u.Port(); port != "" {
			u.Host = net.JoinHostPort("localhost", port)
		}
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u.String())
	case "darwin":
		cmd = exec.Command("open", u.String())
	default:
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return errors.New("there's no browser here")
		}
		cmd = exec.Command("xdg-open", u.String())
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait() //nolint:errcheck // Whether it opened shows in the browser.
	return nil
}
