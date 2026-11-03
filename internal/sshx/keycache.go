package sshx

import (
	"sync"

	"golang.org/x/crypto/ssh"
)

// KeyCache retains only signers decrypted with a passphrase, in process memory.
// The zero value is ready to use and safe for concurrent Dials. Do not copy it.
// Its indirect private storage keeps ordinary fmt output from traversing keys;
// it deliberately implements no formatting or serialization methods.
type KeyCache struct {
	mu         sync.Mutex
	data       *keyCacheData
	generation uint64
}

type keyCacheData struct{ entries map[string]cachedKey }
type cachedKey struct {
	hash   [32]byte
	signer ssh.Signer
}

// Clear drops cached signers, including results of decryptions already in flight.
// It cannot erase copies still in use by SSH or guarantee Go heap zeroization.
func (c *KeyCache) Clear() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.data = nil
	c.generation++
}

func (c *KeyCache) get(file string, hash [32]byte) (ssh.Signer, uint64) {
	if c == nil {
		return nil, 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.data != nil {
		if entry, ok := c.data.entries[file]; ok {
			if entry.hash == hash {
				return entry.signer, c.generation
			}
			delete(c.data.entries, file)
		}
	}
	return nil, c.generation
}

// put reports whether the signer was stored: not without a cache, or after
// a Clear since the matching get.
func (c *KeyCache) put(file string, hash [32]byte, signer ssh.Signer, generation uint64) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.generation != generation {
		return false
	}
	if c.data == nil {
		c.data = &keyCacheData{entries: make(map[string]cachedKey)}
	}
	c.data.entries[file] = cachedKey{hash: hash, signer: signer}
	return true
}
