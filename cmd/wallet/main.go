// Command wallet creates accounts and sends transactions to a gochain node.
package main

import (
	"bytes"
	"crypto/mldsa"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/mauri870/gochain"
)

const usage = `usage: wallet <command> [flags]

commands:
  keygen   create a key file
  address  print the address of a key file
  balance  print the balance of an account
  send     sign and send a transaction`

// keyPrefix starts a key file, and is followed by the seed of the key
const keyPrefix = "ML-DSA-87 "

var client = &http.Client{Timeout: 10 * time.Second}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New(usage)
	}

	command := args[0]
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	keyFile := flags.String("key", "wallet.key", "The key file")
	node := flags.String("node", "http://localhost:3000", "The URL of the node")
	to := flags.String("to", "", "The address of the receiver")
	amount := flags.Uint64("amount", 0, "The amount to send")
	data := flags.String("data", "", "A JSON value to store")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}

	if command == "keygen" {
		address, err := generateKey(*keyFile)
		if err != nil {
			return err
		}
		fmt.Fprintln(out, address)
		return nil
	}

	if command != "address" && command != "balance" && command != "send" {
		return errors.New(usage)
	}

	key, err := readKey(*keyFile)
	if err != nil {
		return err
	}
	address := gochain.Address(key.PublicKey())

	if command == "address" {
		fmt.Fprintln(out, address)
		return nil
	}

	var account struct {
		Balance uint64 `json:"balance"`
		Nonce   uint64 `json:"nonce"`
	}
	if err := call(http.MethodGet, *node+"/api/accounts/"+address, nil, &account); err != nil {
		return err
	}

	if command == "balance" {
		fmt.Fprintln(out, account.Balance)
		return nil
	}

	transaction := gochain.Transaction{To: *to, Amount: *amount, Nonce: account.Nonce}
	if *data != "" {
		transaction.Data = json.RawMessage(*data)
	}
	if err := transaction.Sign(key); err != nil {
		return err
	}

	var response struct {
		ID string `json:"id"`
	}
	if err := call(http.MethodPost, *node+"/api/transactions", transaction, &response); err != nil {
		return err
	}

	fmt.Fprintln(out, response.ID)

	return nil
}

// generateKey writes the seed of a new key to a file that must not exist, and
// returns the address of the account
func generateKey(path string) (string, error) {
	key, err := mldsa.GenerateKey(mldsa.MLDSA87())
	if err != nil {
		return "", err
	}

	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}

	_, err = fmt.Fprintln(file, keyPrefix+hex.EncodeToString(key.Bytes()))
	if err := errors.Join(err, file.Close()); err != nil {
		return "", err
	}

	return gochain.Address(key.PublicKey()), nil
}

func readKey(path string) (*mldsa.PrivateKey, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	encoded, found := strings.CutPrefix(strings.TrimSpace(string(content)), keyPrefix)
	seed, err := hex.DecodeString(encoded)
	if !found || err != nil || len(seed) != mldsa.PrivateKeySize {
		return nil, fmt.Errorf("%s: not an ML-DSA-87 key file", path)
	}

	return mldsa.NewPrivateKey(mldsa.MLDSA87(), seed)
}

// call sends a request with an optional JSON body and decodes the response
func call(method, address string, body, response any) error {
	var encoded []byte
	if body != nil {
		var err error
		if encoded, err = json.Marshal(body); err != nil {
			return err
		}
	}

	req, err := http.NewRequest(method, address, bytes.NewReader(encoded))
	if err != nil {
		return err
	}

	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		var failure struct {
			Error string `json:"error"`
		}
		if err := json.NewDecoder(res.Body).Decode(&failure); err != nil {
			return fmt.Errorf("unexpected status %s", res.Status)
		}
		return errors.New(failure.Error)
	}

	return json.NewDecoder(res.Body).Decode(response)
}
