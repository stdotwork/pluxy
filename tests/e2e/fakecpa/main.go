package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"

	"gopkg.in/yaml.v3"
)

type config struct {
	Host   string `yaml:"host"`
	Port   int    `yaml:"port"`
	Server struct {
		Host *string `yaml:"host"`
		Port *int    `yaml:"port"`
	} `yaml:"server"`
}

func main() {
	path := flag.String("config", "", "config file")
	flag.Parse()
	if *path == "" {
		wd, _ := os.Getwd()
		*path = filepath.Join(wd, "config.yaml")
	}
	b, err := os.ReadFile(*path)
	if err != nil {
		log.Fatal(err)
	}
	var c config
	if err := yaml.Unmarshal(b, &c); err != nil {
		log.Fatal(err)
	}
	host, port := c.Host, c.Port
	if c.Server.Host != nil {
		host = *c.Server.Host
	}
	if c.Server.Port != nil {
		port = *c.Server.Port
	}
	if port == 0 {
		port = 8317
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Fprintf(os.Stderr, "fake CLIProxyAPI listening on %s\n", ln.Addr())
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"served_by":"fake-cliproxyapi","path":%q}`, r.URL.Path)
	})}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() { _ = srv.Serve(ln) }()
	<-ctx.Done()
	_ = srv.Shutdown(context.Background())
}
