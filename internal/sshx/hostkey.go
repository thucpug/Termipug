package sshx

import (
	"bytes"
	"encoding/base64"
	"slices"
	"strings"

	"golang.org/x/crypto/ssh"

	"termipug/internal/model"
)

// hostKeys is the set of host keys trusted for one server.
type hostKeys struct {
	records  []model.KnownHost
	accepted [][]byte // trusted by the user during this connection attempt
	types    []string // key types to ask for first
}

func newHostKeys(known []model.KnownHost) *hostKeys {
	k := &hostKeys{}
	for _, r := range known {
		if !r.Deleted {
			k.records = append(k.records, r)
			k.types = append(k.types, r.Type)
		}
	}
	return k
}

func (k *hostKeys) trusts(key ssh.PublicKey) bool {
	blob := key.Marshal()
	for _, r := range k.records {
		if b, err := base64.StdEncoding.DecodeString(r.Key); err == nil && bytes.Equal(b, blob) {
			return true
		}
	}
	return slices.ContainsFunc(k.accepted, func(b []byte) bool { return bytes.Equal(b, blob) })
}

func (k *hostKeys) accept(key ssh.PublicKey) {
	k.accepted = append(k.accepted, key.Marshal())
	k.types = append([]string{key.Type()}, k.types...)
}

// old lists the trusted records, those of keyType first.
func (k *hostKeys) old(keyType string) []model.KnownHost {
	list := slices.Clone(k.records)
	slices.SortStableFunc(list, func(a, b model.KnownHost) int {
		if (a.Type == keyType) == (b.Type == keyType) {
			return 0
		}
		if a.Type == keyType {
			return -1
		}
		return 1
	})
	return list
}

// algorithms returns the host key algorithms to offer. The client's order
// decides, so the trusted types come first: a server that gained a new key type
// raises no false alarm. All other types follow, so a server that lost the
// trusted ones still completes the key exchange and the user is asked.
func (k *hostKeys) algorithms(legacy bool) []string {
	rsa := []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
	if legacy {
		rsa = append(rsa, ssh.KeyAlgoRSA)
	}
	all := append([]string{ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521}, rsa...)
	for _, a := range ssh.SupportedAlgorithms().HostKeys {
		// Certificates would need a CA list, which this app does not have.
		if !strings.Contains(a, "-cert-") {
			all = append(all, a)
		}
	}
	var list []string
	add := func(algos ...string) {
		for _, a := range algos {
			if slices.Contains(all, a) && !slices.Contains(list, a) {
				list = append(list, a)
			}
		}
	}
	for _, t := range k.types {
		if t == ssh.KeyAlgoRSA {
			add(rsa...)
		} else {
			add(t)
		}
	}
	add(all...)
	return list
}
