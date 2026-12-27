package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mauri870/gochain"
)

func output(t *testing.T, args ...string) string {
	t.Helper()

	var out strings.Builder
	if err := run(args, &out); err != nil {
		t.Fatalf("%v: %v", args, err)
	}

	return strings.TrimSpace(out.String())
}

func TestKeyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wallet.key")

	address := output(t, "keygen", "-key", path)
	if got := output(t, "address", "-key", path); got != address {
		t.Errorf("address = %s, want %s", got, address)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Errorf("mode = %o, want 600", got)
	}

	// an existing key is never overwritten
	if err := run([]string{"keygen", "-key", path}, io.Discard); err == nil {
		t.Error("expected an error")
	}
}

func TestOldKeyFile(t *testing.T) {
	// a bare seed, as written for Ed25519 keys
	path := filepath.Join(t.TempDir(), "wallet.key")
	if err := os.WriteFile(path, []byte(strings.Repeat("ab", 32)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := run([]string{"address", "-key", path}, io.Discard); err == nil {
		t.Error("expected an error")
	}
}

func TestSend(t *testing.T) {
	var received gochain.Transaction

	node := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			io.WriteString(w, `{"balance":50,"nonce":3}`)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
			t.Error(err)
		}
		io.WriteString(w, `{"id":"sent"}`)
	}))
	defer node.Close()

	path := filepath.Join(t.TempDir(), "wallet.key")
	address := output(t, "keygen", "-key", path)

	if got := output(t, "balance", "-key", path, "-node", node.URL); got != "50" {
		t.Errorf("balance = %s, want 50", got)
	}

	got := output(t, "send", "-key", path, "-node", node.URL, "-to", address, "-amount", "7", "-data", `{"note": "hi"}`)
	if got != "sent" {
		t.Errorf("output = %s, want sent", got)
	}

	if received.From != address || received.To != address || received.Amount != 7 || received.Nonce != 3 {
		t.Errorf("transaction = %+v", received)
	}
}

func TestNodeError(t *testing.T) {
	node := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error":"rejected"}`)
	}))
	defer node.Close()

	path := filepath.Join(t.TempDir(), "wallet.key")
	output(t, "keygen", "-key", path)

	err := run([]string{"balance", "-key", path, "-node", node.URL}, io.Discard)
	if err == nil || err.Error() != "rejected" {
		t.Errorf("error = %v, want rejected", err)
	}
}
