//go:build linux

package hostd

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// RecordFile is rookeryd's own record in its state directory.
const RecordFile = "record.json"

// Record is what rookeryd keeps of its host between runs: the accounts it
// acts as and what the applies left. Join writes it first when it names
// the agent; each apply that is not a check updates it.
type Record struct {
	// Agent is the account use-level methods act as (default agent).
	Agent string `json:"agent,omitempty"`
	// Operator is the account people log in as, if the host has one.
	Operator string `json:"operator,omitempty"`
	// Last is the last apply, failed or not.
	Last *LastApply `json:"last,omitempty"`
	// Good is the last apply that succeeded; Type and Applied are what
	// it applied. The host publishes a facet for each feature of Applied.
	Good    *LastApply      `json:"good,omitempty"`
	Type    string          `json:"type,omitempty"`
	Applied []FeatureRecord `json:"applied,omitempty"`
}

// FeatureRecord is a feature the last good apply applied.
type FeatureRecord struct {
	Plugin  string `json:"plugin"`
	Version string `json:"version"`
	// Definition is the feature as rookery.plugin's FeatureDefinition,
	// encoded (plugindef.EncodeFeature).
	Definition []byte `json:"definition"`
	// Config is its Config, encoded, without the fields marked
	// rookery.ui.secret.
	Config []byte `json:"config"`
	// Interfaces are the interface documents its plugin declares for the
	// feature's service, canonical.
	Interfaces [][]byte `json:"interfaces,omitempty"`
}

// LastApply is one apply as the record keeps it.
type LastApply struct {
	Revision uint64    `json:"revision"`
	SHA256   string    `json:"sha256"`
	At       time.Time `json:"at"`
	OK       bool      `json:"ok"`
}

// agent is the agent's account, agent by default.
func (r Record) agent() string {
	if r.Agent == "" {
		return "agent"
	}
	return r.Agent
}

// ReadRecord reads a layout's record; an empty one when there is none.
func ReadRecord(l Layout) (Record, error) {
	var r Record
	p := filepath.Join(l.State, RecordFile)
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return Record{}, fmt.Errorf("%s: %w", p, err)
	}
	return r, nil
}

// WriteRecord writes a layout's record.
func WriteRecord(l Layout, r Record) error {
	if err := os.MkdirAll(l.State, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(l.State, RecordFile), append(b, '\n'), 0o600)
}

func writeAtomic(p string, b []byte, mode os.FileMode) error {
	tmp := p + ".new"
	if err := os.WriteFile(tmp, b, mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}
