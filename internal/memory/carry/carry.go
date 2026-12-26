package carry

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

// Memory is one memory in the file.
type Memory struct {
	Title string    `json:"title"`
	Body  string    `json:"body"`
	Kind  string    `json:"kind"`
	Made  time.Time `json:"made"`
}

// ID names a memory by what it says, so that what the user chose from a file is
// what is taken from it.
func (m Memory) ID() string {
	text, _ := json.Marshal([]string{m.Title, m.Body, m.Kind})
	sum := sha256.Sum256(text)
	return hex.EncodeToString(sum[:12])
}

// file is the whole file. Sum is over Memories without white space, so an editor
// that only lays the file out anew does no harm. It finds a file that was damaged
// or edited; it does not prove who wrote it.
type file struct {
	Version  int             `json:"marshal_memories"`
	Written  time.Time       `json:"written"`
	Memories json.RawMessage `json:"memories"`
	Sum      string          `json:"sum"`
}

const (
	version  = 1
	largest  = 32 << 20 // bytes
	mostKept = 5000
)

var (
	errOther   = errors.New("this is not a file with memories of Marshal")
	errNewer   = errors.New("this file is from a newer Marshal")
	errAltered = errors.New("this file was changed or damaged after it was written, so nothing is taken from it")
	errLarge   = errors.New("these are too many memories for one file")
)

// Write returns the file.
func Write(all []Memory) ([]byte, error) {
	if all == nil {
		all = []Memory{}
	}
	memories, err := json.Marshal(all)
	if err != nil {
		return nil, fmt.Errorf("the file could not be made: %w", err)
	}
	data, err := json.MarshalIndent(file{version, time.Now().UTC(), memories, sum(memories)}, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("the file could not be made: %w", err)
	}
	if len(all) > mostKept || len(data) >= largest {
		return nil, errLarge
	}
	return append(data, '\n'), nil
}

// Read returns what is in a file, and refuses one that is not as it was written.
func Read(data []byte) ([]Memory, error) {
	if len(data) > largest {
		return nil, errLarge
	}
	var f file
	if json.Unmarshal(data, &f) != nil || f.Version < 1 {
		return nil, errOther
	}
	if f.Version > version {
		return nil, errNewer
	}
	var tight bytes.Buffer
	if json.Compact(&tight, f.Memories) != nil || sum(tight.Bytes()) != f.Sum {
		return nil, errAltered
	}
	var all []Memory
	strict := json.NewDecoder(bytes.NewReader(f.Memories))
	strict.DisallowUnknownFields() // what the user would not be shown is not passed over
	if strict.Decode(&all) != nil {
		return nil, errOther
	}
	if _, err := strict.Token(); err != io.EOF {
		return nil, errOther
	}
	if len(all) > mostKept {
		return nil, errLarge
	}
	return all, nil
}

func sum(memories []byte) string {
	s := sha256.Sum256(memories)
	return hex.EncodeToString(s[:])
}
