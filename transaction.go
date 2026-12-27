package gochain

import (
	"crypto/ed25519"
	"crypto/sha512"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

// MaxDataSize is the largest data a transaction can carry, in bytes of JSON
const MaxDataSize = 4096

var (
	// ErrInvalidData indicates that the data of a transaction cannot be stored
	ErrInvalidData = errors.New("invalid transaction data")
	// ErrInvalidAddress indicates that a string is not an account address
	ErrInvalidAddress = errors.New("invalid address")
	// ErrInvalidSignature indicates that a transaction was not signed by its sender
	ErrInvalidSignature = errors.New("invalid signature")
)

// Transaction moves an amount from one account to another and can carry data.
// The first transaction of a block is the coinbase, which has no sender and no
// signature and creates the reward of the miner.
type Transaction struct {
	From      string          `json:"from"`      // From is the address of the sender
	To        string          `json:"to"`        // To is the address of the receiver
	Amount    uint64          `json:"amount"`    // Amount is the value moved
	Nonce     uint64          `json:"nonce"`     // Nonce counts the transactions of the sender, starting at 0
	Data      json.RawMessage `json:"data"`      // Data is an optional JSON value
	Signature string          `json:"signature"` // Signature is the Ed25519 signature of the sender
}

// Address returns the address of the account that owns a public key
func Address(key ed25519.PublicKey) string {
	return hex.EncodeToString(key)
}

// parseAddress returns the public key of an address. Only lowercase hex is
// accepted, so that an account has a single spelling.
func parseAddress(address string) (ed25519.PublicKey, error) {
	key, err := hex.DecodeString(address)
	if err != nil || len(key) != ed25519.PublicKeySize || Address(key) != address {
		return nil, fmt.Errorf("%w: %q", ErrInvalidAddress, address)
	}

	return key, nil
}

// Sign sets the sender of the transaction to the owner of key and signs it
func (t *Transaction) Sign(key ed25519.PrivateKey) error {
	t.From = Address(key.Public().(ed25519.PublicKey))

	data, err := canonicalData(t.Data)
	if err != nil {
		return err
	}
	t.Data = data

	payload, err := t.signingBytes()
	if err != nil {
		return err
	}
	t.Signature = hex.EncodeToString(ed25519.Sign(key, payload))

	return nil
}

// ID identifies a transaction by everything that is signed
func (t Transaction) ID() (string, error) {
	payload, err := t.signingBytes()
	if err != nil {
		return "", err
	}

	sum := sha512.Sum384(payload)

	return hex.EncodeToString(sum[:]), nil
}

// signingBytes is the encoding covered by the signature: the string
// "gochain/transaction", the sender, the receiver, the amount, the nonce and
// the data. See appendString and binary.BigEndian for the format.
func (t Transaction) signingBytes() ([]byte, error) {
	data, err := canonicalData(t.Data)
	if err != nil {
		return nil, err
	}

	var payload []byte
	payload = appendString(payload, "gochain/transaction")
	payload = appendString(payload, t.From)
	payload = appendString(payload, t.To)
	payload = binary.BigEndian.AppendUint64(payload, t.Amount)
	payload = binary.BigEndian.AppendUint64(payload, t.Nonce)
	payload = appendString(payload, string(data))

	return payload, nil
}

// verify checks everything about a transaction from an account that does not
// depend on the state of the chain
func (t Transaction) verify() error {
	key, err := parseAddress(t.From)
	if err != nil {
		return err
	}

	if _, err := parseAddress(t.To); err != nil {
		return err
	}

	payload, err := t.signingBytes()
	if err != nil {
		return err
	}

	signature, err := hex.DecodeString(t.Signature)
	if err != nil || hex.EncodeToString(signature) != t.Signature || !ed25519.Verify(key, payload, signature) {
		return ErrInvalidSignature
	}

	return nil
}

func (t Transaction) clone() Transaction {
	t.Data = slices.Clone(t.Data)
	return t
}

// appendString appends the length of s as an 8 byte big-endian integer and then
// s. The length keeps two different lists of strings from producing the same
// bytes.
func appendString(payload []byte, s string) []byte {
	payload = binary.BigEndian.AppendUint64(payload, uint64(len(s)))
	return append(payload, s...)
}

// canonicalData returns data as encoding/json writes it: without insignificant
// whitespace and with HTML characters escaped. Signing and hashing this form
// means a transaction stays valid after being sent as JSON. Missing data is the
// same as null.
func canonicalData(data json.RawMessage) (json.RawMessage, error) {
	canonical, err := json.Marshal(data)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidData, err)
	}

	if len(canonical) > MaxDataSize {
		return nil, fmt.Errorf("%w: larger than %d bytes", ErrInvalidData, MaxDataSize)
	}

	return canonical, nil
}
