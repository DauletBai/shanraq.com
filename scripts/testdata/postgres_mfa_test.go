// Shared fixture for the generated PostgreSQL applications.
package main

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

func enrollmentCodes(t *testing.T, body []byte) (ticket, confirm, next string) {
	t.Helper()
	var setup map[string]string
	if err := json.Unmarshal(body, &setup); err != nil {
		t.Fatal(err)
	}
	secret, err := base32.StdEncoding.DecodeString(setup["secret"])
	if err != nil {
		t.Fatal(err)
	}
	// RFC 6238 client. Use adjacent accepted time steps to avoid waiting
	// for the next code or submitting the enrollment code twice.
	code := func(step int64) string {
		mac := hmac.New(sha1.New, secret)
		mac.Write(binary.BigEndian.AppendUint64(nil, uint64(step)))
		digest := mac.Sum(nil)
		n := binary.BigEndian.Uint32(digest[digest[len(digest)-1]&15:]) & 0x7fffffff
		return fmt.Sprintf("%06d", n%1000000)
	}
	step := time.Now().Unix() / 30
	if setup["ticket"] == "" || len(secret) != 20 {
		t.Fatal("incomplete enrollment response")
	}
	return setup["ticket"], code(step), code(step + 1)
}
