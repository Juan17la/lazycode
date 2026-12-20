// Command shop serves the shop's web pages.
package main

import (
	"flag"
	"log"
	"net/http"

	"shop/web"
)

func main() {
	addr := flag.String("addr", ":8080", "address to listen on")
	flag.Parse()
	log.Printf("listening on %s", *addr)
	log.Fatal(http.ListenAndServe(*addr, web.Routes()))
}
