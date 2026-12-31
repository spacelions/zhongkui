// Package ai defines zk's reviewing-AI types, adapter contract, and vendor
// registry. Concrete vendor adapters live in sibling subpackages, import this
// package, and translate their CLI, hook wire format, and output envelope into
// zk's types; this package never imports any adapter or names any concrete AI
// vendor.
//
// ai.go defines ErrVendor, the Adapter contract that vendor packages
// implement, and Registry, which routes calls by vendor name without importing
// any concrete adapter.
package ai

import (
	"errors"
	"fmt"
	"strings"
)

// ErrVendor is wrapped when zk has no adapter for the requested AI vendor.
var ErrVendor = errors.New("unknown AI vendor")

// Adapter is one reviewing AI vendor's anti-corruption layer. Each vendor
// package implements Adapter and translates its protocol directly into zk's
// types without starting any process.
type Adapter interface {
	Name() string
	Prepare(a Assignment) (Program, error)
	Reply(home string, raw []byte, decide func(ToolUse) Decision) ([]byte, error)
	ReadReport(outputDir, fileName string) (Report, error)
}

// Registry routes Prepare, Reply, and ReadReport calls to the registered
// Adapter matching the requested vendor name. The zero value rejects every
// vendor with ErrVendor.
type Registry struct {
	byName map[string]Adapter
}

// NewRegistry builds a Registry keyed by each adapter's trimmed Name. Nil
// entries and adapters with a blank name are ignored.
func NewRegistry(adapters ...Adapter) Registry {
	byName := make(map[string]Adapter, len(adapters))
	for _, a := range adapters {
		if a == nil {
			continue
		}
		name := strings.TrimSpace(a.Name())
		if name == "" {
			continue
		}
		byName[name] = a
	}
	return Registry{byName: byName}
}

func (r Registry) lookup(vendor string) (Adapter, error) {
	if strings.TrimSpace(vendor) == "" {
		return nil, fmt.Errorf("%w: vendor name is empty", ErrVendor)
	}
	adapter, ok := r.byName[vendor]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrVendor, vendor)
	}
	return adapter, nil
}

// Prepare validates the vendor name and delegates to the matching adapter.
func (r Registry) Prepare(a Assignment) (Program, error) {
	adapter, err := r.lookup(a.Vendor)
	if err != nil {
		return Program{}, err
	}
	return adapter.Prepare(a)
}

// Reply validates the vendor name and callback and delegates to the matching
// adapter.
func (r Registry) Reply(
	vendor, home string, raw []byte, decide func(ToolUse) Decision,
) ([]byte, error) {
	adapter, err := r.lookup(vendor)
	if err != nil {
		return nil, err
	}
	if decide == nil {
		return nil, errors.New("decision callback is required")
	}
	return adapter.Reply(home, raw, decide)
}

// ReadReport validates the vendor name and delegates to the matching adapter.
func (r Registry) ReadReport(
	vendor, outputDir, fileName string,
) (Report, error) {
	adapter, err := r.lookup(vendor)
	if err != nil {
		return Report{}, err
	}
	return adapter.ReadReport(outputDir, fileName)
}
