// xqlvpn-dir makes the signing key and signs server directories (see vpn/directory.go).
//
//	xqlvpn-dir genkey KEYFILE              writes a new private key, prints the public key
//	xqlvpn-dir sign KEYFILE SERVERS.json   prints the record for the servers in the file
//	xqlvpn-dir check RECORD-or-FILE        checks a record with the key built into the app
//	xqlvpn-dir pieces RECORD-or-FILE       prints the record in pieces for DNS, one per line
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/Freecode100Year/XiaoQinLi-VPN/core/vpn"
)

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "usage: xqlvpn-dir genkey KEYFILE | sign KEYFILE SERVERS.json | check RECORD")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "genkey":
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		die(err)
		f, err := os.OpenFile(os.Args[2], os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		die(err)
		_, err = f.WriteString(base64.RawURLEncoding.EncodeToString(priv.Seed()) + "\n")
		die(err)
		die(f.Close())
		fmt.Println(base64.RawURLEncoding.EncodeToString(pub))
	case "sign":
		if vpn.DirectorySecretIsPlaceholder() {
			die(fmt.Errorf("built without the release servers: build with -tags xqlservers"))
		}
		if len(os.Args) < 4 {
			die(fmt.Errorf("sign needs KEYFILE SERVERS.json"))
		}
		b, err := os.ReadFile(os.Args[2])
		die(err)
		seed, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(string(b)))
		die(err)
		if len(seed) != ed25519.SeedSize {
			die(fmt.Errorf("bad key file"))
		}
		js, err := os.ReadFile(os.Args[3])
		die(err)
		var servers []vpn.Server
		die(json.Unmarshal(js, &servers))
		rec, err := vpn.SignDirectory(vpn.Directory{V: 1, Issued: time.Now().Unix(), Servers: servers},
			ed25519.NewKeyFromSeed(seed))
		die(err)
		if _, err := vpn.ParseDirectory(rec); err != nil {
			die(fmt.Errorf("the key does not match the app's key: %v", err))
		}
		fmt.Println(rec)
	case "pieces":
		rec := os.Args[2]
		if b, err := os.ReadFile(rec); err == nil {
			rec = string(b)
		}
		for _, p := range vpn.DirectoryPieces(strings.TrimSpace(rec)) {
			fmt.Println(p)
		}
	case "check":
		rec := os.Args[2]
		if b, err := os.ReadFile(rec); err == nil {
			rec = string(b)
		}
		d, err := vpn.ParseDirectory(rec)
		die(err)
		fmt.Printf("ok: issued %s, %d servers\n", time.Unix(d.Issued, 0).UTC().Format(time.RFC3339), len(d.Servers))
		for _, s := range d.Servers {
			fmt.Printf("  %s %s port %d\n", s.Name, s.Prefix, s.Port)
		}
	default:
		die(fmt.Errorf("unknown command %q", os.Args[1]))
	}
}

func die(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "xqlvpn-dir:", err)
		os.Exit(1)
	}
}
