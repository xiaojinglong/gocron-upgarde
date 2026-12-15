// Command gocron-node
package main

import (
	"crypto/tls"
	"errors"
	"flag"
	"io"
	"net"
	"os"
	"runtime"
	"strconv"
	"strings"

	"github.com/ouqiang/gocron"
	"github.com/ouqiang/gocron/internal/modules/rpc/auth"
	"github.com/ouqiang/gocron/internal/modules/rpc/server"
	"github.com/ouqiang/gocron/internal/modules/utils"
	"github.com/ouqiang/goutil"
	log "github.com/sirupsen/logrus"
)

var (
	AppVersion, BuildDate, GitCommit string
)

func main() {
	licenses := flag.Bool("licenses", false, "print project and third-party license notices")
	var serverAddr string
	var allowRoot bool
	var version bool
	var CAFile string
	var certFile string
	var keyFile string
	var enableTLS bool
	var allowInsecure bool
	var logLevel string
	flag.BoolVar(&allowRoot, "allow-root", false, "./gocron-node -allow-root")
	flag.StringVar(&serverAddr, "s", "0.0.0.0:5921", "./gocron-node -s ip:port")
	flag.BoolVar(&version, "v", false, "./gocron-node -v")
	flag.BoolVar(&enableTLS, "enable-tls", false, "./gocron-node -enable-tls")
	flag.BoolVar(&allowInsecure, "allow-insecure", false, "permit connections without TLS on loopback for development only; command signatures are still required")
	flag.StringVar(&CAFile, "ca-file", "", "./gocron-node -ca-file path")
	flag.StringVar(&certFile, "cert-file", "", "./gocron-node -cert-file path")
	flag.StringVar(&keyFile, "key-file", "", "./gocron-node -key-file path")
	flag.StringVar(&logLevel, "log-level", "info", "-log-level error")
	flag.Parse()
	if *licenses {
		if err := notices.Write(os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
	}
	level, err := log.ParseLevel(logLevel)
	if err != nil {
		log.Fatal(err)
	}
	log.SetLevel(level)

	if version {
		goutil.PrintAppVersion(AppVersion, GitCommit, BuildDate)
		return
	}
	if compiledStandaloneNode != "" {
		if runtime.GOOS != "windows" && os.Getuid() == 0 && !allowRoot {
			log.Fatal("Do not run gocron-node as root user")
		}
		invalidFlag := flag.NArg() != 0
		flag.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "allow-root", "log-level":
			default:
				invalidFlag = true
			}
		})
		if invalidFlag {
			log.Fatal("standalone node does not accept address or TLS configuration overrides")
		}
		addr, tlsConfig, verifier, err := loadStandaloneNode(compiledStandaloneNode)
		if err != nil {
			log.Fatal(err)
		}
		server.StartStandalone(addr, tlsConfig, verifier)
		return
	}
	if !enableTLS {
		host, _, err := net.SplitHostPort(serverAddr)
		if err != nil || !allowInsecure || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() {
			log.Fatal("mutual TLS is required (insecure development is limited to an explicitly configured loopback address)")
		}
	}

	if enableTLS {
		if !utils.FileExist(CAFile) {
			log.Fatalf("failed to read ca cert file: %s", CAFile)
		}
		if !utils.FileExist(certFile) {
			log.Fatalf("failed to read server cert file: %s", certFile)
			return
		}
		if !utils.FileExist(keyFile) {
			log.Fatalf("failed to read server key file: %s", keyFile)
			return
		}
	}

	certificate := auth.Certificate{
		CAFile:   strings.TrimSpace(CAFile),
		CertFile: strings.TrimSpace(certFile),
		KeyFile:  strings.TrimSpace(keyFile),
	}

	if runtime.GOOS != "windows" && os.Getuid() == 0 && !allowRoot {
		log.Fatal("Do not run gocron-node as root user")
		return
	}

	rotationStatePath := os.Getenv("GOCRON_NODE_ROTATION_STATE_FILE")
	if rotationStatePath != "" && !enableTLS {
		log.Fatal("online node key rotation requires mutual TLS")
	}
	verifier, err := loadNodeVerifierWithRotation(os.Getenv("GOCRON_NODE_ID"), os.Getenv("GOCRON_NODE_ID_FILE"), os.Getenv("GOCRON_NODE_KEY_FILE"), rotationStatePath)
	if err != nil {
		log.Fatal(err)
	}
	server.Start(serverAddr, enableTLS, certificate, verifier)
}

func loadStandaloneNode(embedded string) (string, *tls.Config, *auth.CommandVerifier, error) {
	cfg, err := auth.ParseStandaloneNode([]byte(embedded))
	if err != nil {
		return "", nil, nil, err
	}
	return cfg.ServerConfig()
}

func loadNodeVerifier(idText, idFile, keyFile string) (*auth.CommandVerifier, error) {
	return loadNodeVerifierWithRotation(idText, idFile, keyFile, "")
}

func loadNodeVerifierWithRotation(idText, idFile, keyFile, rotationStatePath string) (*auth.CommandVerifier, error) {
	if (idText == "") == (idFile == "") {
		return nil, errors.New("configure exactly one of GOCRON_NODE_ID and GOCRON_NODE_ID_FILE")
	}
	if idFile != "" {
		value, err := readSmallFile(idFile, 32)
		if err != nil {
			return nil, errors.New("could not read GOCRON_NODE_ID_FILE")
		}
		idText = value
	}
	id, err := strconv.ParseInt(idText, 10, 64)
	if err != nil || id <= 0 || strconv.FormatInt(id, 10) != idText {
		return nil, errors.New("configured node ID must be a positive decimal integer")
	}
	key := compiledBootstrapKey
	if keyFile != "" {
		if key != "" {
			return nil, errors.New("compiled node identity cannot be combined with GOCRON_NODE_KEY_FILE")
		}
		key, err = readSmallFile(keyFile, 64)
		if err != nil {
			return nil, errors.New("could not read GOCRON_NODE_KEY_FILE")
		}
	}
	if key == "" {
		return nil, errors.New("configure GOCRON_NODE_KEY_FILE")
	}
	if rotationStatePath != "" {
		return auth.NewRotatingCommandVerifier(id, key, rotationStatePath)
	}
	return auth.NewCommandVerifier(id, key)
}

func readSmallFile(path string, limit int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit {
		return "", errors.New("invalid node identity or key file")
	}
	return strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r"), nil
}
