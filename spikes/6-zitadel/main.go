// Spike 6: Zitadel v4 at https://id.mesh.internal, set up through its APIs,
// and Sparrow's web.OIDCAuthenticator against its real tokens.
//
//	go run . ca DIR            the mesh services CA and a leaf for id.mesh.internal
//	go run . setup DIR         set Zitadel up (DIR/setup-key.json in, DIR/state.json out)
//	go run . check DIR         sign in test users and check the hub's authenticator
//
// RK6_ADDR=127.0.0.1:48443 dials id.mesh.internal there (from the Docker host).
package main

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: spike ca|setup|check DIR")
		os.Exit(2)
	}
	dir := os.Args[2]
	if err := run(os.Args[1], dir); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(cmd, dir string) error {
	certDir := filepath.Join(dir, "certs")
	if cmd == "ca" {
		return makeCA(certDir, "id.mesh.internal")
	}
	hc, err := meshClient(filepath.Join(certDir, "ca.pem"))
	if err != nil {
		return err
	}
	statePath := filepath.Join(dir, "state.json")
	switch cmd {
	case "setup":
		t := time.Now()
		tok, err := signIn(hc, filepath.Join(dir, "setup-key.json"))
		if err != nil {
			return fmt.Errorf("setup account sign-in: %w", err)
		}
		fmt.Printf("%-40s %4d ms\n", "setup account signed in", time.Since(t).Milliseconds())
		return runSetup(&zitadel{hc: hc, token: tok}, statePath)
	case "token": // the setup account's access token, for poking at the API by hand
		tok, err := signIn(hc, filepath.Join(dir, "setup-key.json"))
		fmt.Println(tok)
		return err
	case "check":
		return runCheck(hc, loadState(statePath), dir, certDir)
	}
	return fmt.Errorf("unknown command %q", cmd)
}
