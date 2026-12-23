package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/IMQS/gowinsvc/service"
	"github.com/IMQS/router/server"
)

func main() {
	os.Exit(realMain())
}

func realMain() (result int) {
	result = 0

	defer func() {
		if err := recover(); err != nil {
			result = 1
			fmt.Printf("%v\n", err)
		}
	}()

	flags := flag.NewFlagSet("router", flag.ExitOnError)
	configFile := flags.String("config", "", "Optional config file for testing")
	showHttpPort := flags.Bool("show-http-port", false, "print the http port to stdout and exit")

	if len(os.Args) > 1 {
		flags.Parse(os.Args[1:])
	}

	server.Conf = &server.Config{}

	err := server.Conf.LoadFile(*configFile)
	if err != nil {
		panic(fmt.Errorf("Error loading '%s': %v", *configFile, err))
	}

	if os.Getenv("DISABLE_HTTPS_REDIRECT") == "1" {
		server.Conf.HTTP.RedirectHTTP = false
	}

	envHttpPort := os.Getenv("HTTP_PORT")
	if envHttpPort != "" {
		port, err := strconv.ParseInt(envHttpPort, 10, 64)
		if err != nil {
			panic(fmt.Errorf("Invalid HTTP_PORT environment variable '%v'", envHttpPort))
		}
		server.Conf.HTTP.Port = uint16(port)
	}

	if *showHttpPort {
		fmt.Printf("%v", server.Conf.HTTP.GetPort())
		result = 0
		return
	}

	envHttpsPort := os.Getenv("HTTPS_PORT")
	if envHttpsPort != "" {
		port, err := strconv.ParseInt(envHttpsPort, 10, 64)
		if err != nil {
			panic(fmt.Errorf("Invalid HTTPS_PORT environment variable '%v'", envHttpsPort))
		}
		server.Conf.HTTP.HTTPSPort = uint16(port)
		server.Conf.HTTP.EnableHTTPS = true
	}

	envSSLPath := os.Getenv("SSL_PATH")
	if envSSLPath != "" {
		server.Conf.HTTP.CertFromDisk = true
		if server.Conf.HTTP.CertFile == "" {
			server.Conf.HTTP.CertFile = envSSLPath + "/fullchain.pem"
		} else {
			server.Conf.HTTP.CertFile = filepath.Join(envSSLPath, filepath.Base(server.Conf.HTTP.CertFile))
		}
		if server.Conf.HTTP.CertKeyFile == "" {
			server.Conf.HTTP.CertKeyFile = envSSLPath + "/privkey.pem"
		} else {
			server.Conf.HTTP.CertKeyFile = filepath.Join(envSSLPath, filepath.Base(server.Conf.HTTP.CertKeyFile))
		}
	}

	server, err := server.NewServer()
	if err != nil {
		panic(fmt.Errorf("Error starting server: %v", err))
	}

	handler := func() error {
		return server.ListenAndServe()
	}

	handlerNoRet := func() {
		handler()
	}
	success := true
	if !service.RunAsService(handlerNoRet) {
		// Run in the foreground
		success = false
		fmt.Print(handler())
	}

	if success {
		result = 0
	} else {
		result = 1
	}
	return
}
