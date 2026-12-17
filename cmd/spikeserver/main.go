// Command spikeserver runs the local fake resumable endpoint for manual
// harness use. GET /debug/sessions shows what it received.
package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"

	"cinemoire/internal/upload/fakeyt"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:0", "listen address")
	flag.Parse()
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	s := fakeyt.New("http://" + ln.Addr().String())
	fmt.Println("listening on http://" + ln.Addr().String())
	log.Fatal(http.Serve(ln, s))
}
