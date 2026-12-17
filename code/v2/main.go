// TTRPG Initiative Tracker: a web interface for building and advancing the
// initiative order, which is mirrored onto a USB-C status screen for the
// players.
//
// Go port of v1/tracker.py. See README.md for configuration.
package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"

	"initiativetracker/internal/config"
	"initiativetracker/internal/web"
)

func main() {
	if err := run(); err != nil {
		if errors.Is(err, errInterrupt) {
			return
		}
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

var errInterrupt = errors.New("interrupted")

func run() error {
	port := flag.Int("port", 8799, "web interface port")
	noBrowser := flag.Bool("no-browser", false, "do not open the browser automatically")
	flag.Usage = usage
	flag.Parse()

	if *noBrowser {
		// Also covers the emulated display auto-open (tests, headless runs).
		web.OpenBrowser = func(string) {}
	}

	configFile := "initiative.json"
	if flag.NArg() > 0 {
		configFile = flag.Arg(0)
	}

	cfg, err := config.Load(configFile)
	if err != nil {
		return err
	}

	server := web.New(cfg, configFile)
	defer server.Close()

	listener, err := net.Listen("tcp", fmt.Sprintf(":%d", *port))
	if err != nil {
		return fmt.Errorf("cannot listen on port %d: %w", *port, err)
	}
	url := fmt.Sprintf("http://localhost:%d", listener.Addr().(*net.TCPAddr).Port)
	log.Printf("web interface: %s", url)
	go web.OpenBrowser(url)
	if cfg.ScreenModel == "LcdEmulated" {
		go web.OpenBrowser(web.EmulatedDisplayURL)
	}

	interrupted := make(chan struct{})
	go func() {
		sigs := make(chan os.Signal, 1)
		signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
		<-sigs
		close(interrupted)
		<-sigs // second Ctrl+C: hard exit
		os.Exit(130)
	}()

	errCh := make(chan error, 1)
	go func() {
		errCh <- server.Serve(listener)
	}()

	select {
	case err := <-errCh:
		return err
	case <-interrupted:
		return errInterrupt
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, "Usage: %s [-h] [-port N] [config_file]\n\n", os.Args[0])
	fmt.Fprintf(os.Stderr, "TTRPG Initiative Tracker (web interface)\n\n")
	fmt.Fprintf(os.Stderr, "positional arguments:\n  config_file\n\n")
	fmt.Fprintf(os.Stderr, "options:\n  -h, --help   show this help message and exit\n  -port N      web interface port (default 8799)\n  -no-browser  do not open the browser automatically\n")
}
