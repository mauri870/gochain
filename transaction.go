package gochain

import (
	"crypto/mldsa"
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

// signatureContext keeps a signature made for something else from being valid
// for a transaction
const signatureContext = "gochain/transaction"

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
//
// Signatures use ML-DSA-87, which is meant to resist quantum computers.
type Transaction struct {
	From      string          `json:"from"`      // From is the address of the sender
	To        string          `json:"to"`        // To is the address of the receiver
	Amount    uint64          `json:"amount"`    // Amount is the value moved
	Nonce     uint64          `json:"nonce"`     // Nonce counts the transactions of the sender, starting at 0
	Data      json.RawMessage `json:"data"`      // Data is an optional JSON value
	PublicKey []byte          `json:"publicKey"` // PublicKey is the ML-DSA-87 key that From is the hash of
	Signature []byte          `json:"signature"` // Signature is the ML-DSA-87 signature of the sender
}

// Address returns the address of the account that owns a public key, which is
// the SHA-384 of the key
func Address(key *mldsa.PublicKey) string {
	sum := sha512.Sum384(key.Bytes())
	return hex.EncodeToString(sum[:])
}

// checkAddress accepts only lowercase hex, so that an account has a single
// spelling
func checkAddress(address string) error {
	sum, err := hex.DecodeString(address)
	if err != nil || len(sum) != sha512.Size384 || hex.EncodeToString(sum) != address {
		return fmt.Errorf("%w: %q", ErrInvalidAddress, address)
	}

	return nil
}

// Sign sets the sender of the transaction to the owner of key, which must be an
// ML-DSA-87 key, and signs it
func (t *Transaction) Sign(key *mldsa.PrivateKey) error {
	public := key.PublicKey()
	if public.Parameters() != mldsa.MLDSA87() {
		return fmt.Errorf("%w: the key is %s, not ML-DSA-87", ErrInvalidSignature, public.Parameters())
	}

	t.From = Address(public)
	t.PublicKey = public.Bytes()

	data, err := canonicalData(t.Data)
	if err != nil {
		return err
	}
	t.Data = data

	payload, err := t.signingBytes()
	if err != nil {
		return err
	}

	t.Signature, err = key.Sign(nil, payload, &mldsa.Options{Context: signatureContext})

	return err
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

// signingBytes is the encoding covered by the signature: the sender, the
// receiver, the amount, the nonce and the data. See appendString and
// binary.BigEndian for the format. The public key is covered through the
// sender, which is its hash.
func (t Transaction) signingBytes() ([]byte, error) {
	data, err := canonicalData(t.Data)
	if err != nil {
		return nil, err
	}

	var payload []byte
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
	if err := checkAddress(t.From); err != nil {
		return err
	}

	if err := checkAddress(t.To); err != nil {
		return err
	}

	key, err := mldsa.NewPublicKey(mldsa.MLDSA87(), t.PublicKey)
	if err != nil || Address(key) != t.From {
		return fmt.Errorf("%w: the public key is not the one of the sender", ErrInvalidSignature)
	}

	payload, err := t.signingBytes()
	if err != nil {
		return err
	}

	if err := mldsa.Verify(key, payload, t.Signature, &mldsa.Options{Context: signatureContext}); err != nil {
		return ErrInvalidSignature
	}

	return nil
}

func (t Transaction) clone() Transaction {
	t.Data = slices.Clone(t.Data)
	t.PublicKey = slices.Clone(t.PublicKey)
	t.Signature = slices.Clone(t.Signature)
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
