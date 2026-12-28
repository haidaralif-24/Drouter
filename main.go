package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

// Release builds set version from the Git tag.
var version = "dev"

func main() {
	if len(os.Args) == 1 {
		fmt.Println("Hello, drouter!")
		return
	}
	switch os.Args[1] {
	case "version", "--version":
		fmt.Println("Drouter", version)
	case "init":
		fmt.Println("DROUTER_MASTER=" + token())
		fmt.Println("DROUTER_ADMIN=" + token())
	case "serve":
		if err := serve(); err != nil {
			log.Fatal(err)
		}
	default:
		log.Fatal("usage: drouter [init|serve|--version]")
	}
}

func serve() error {
	path := os.Getenv("DROUTER_STATE")
	if path == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		path = filepath.Join(dir, "drouter", "gateway.state")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("state lock: %w", err)
	}
	a, err := openApp(path, os.Getenv("DROUTER_MASTER"), os.Getenv("DROUTER_ADMIN"))
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	servers := []*http.Server{
		{Addr: "127.0.0.1:8080", Handler: a.api()},
		{Addr: "127.0.0.1:8081", Handler: a.admin()},
	}
	errs := make(chan error, 2)
	for _, s := range servers {
		s.ReadHeaderTimeout = 5 * time.Second
		s.ReadTimeout = 30 * time.Second
		s.WriteTimeout = 9 * time.Minute
		s.IdleTimeout = time.Minute
		ln, err := net.Listen("tcp", s.Addr)
		if err != nil {
			return err
		}
		defer ln.Close()
		go func() { errs <- s.Serve(ln) }()
	}
	log.Print("Drouter API on 127.0.0.1:8080, private dashboard on http://127.0.0.1:8081")
	go a.refresh(ctx)
	select {
	case err := <-errs:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, s := range servers {
		if err := s.Shutdown(shutdown); err != nil {
			return err
		}
	}
	return nil
}
