// vendors.go holds the registry of AI review tools available to runner.
// Entry points construct concrete vendor clients from internal/ai/* and pass
// them in through NewVendors so runner stays independent of specific vendors.

package runner

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spacelions/zhongkui/internal/ai"
)

// Vendors maps configured AI vendor names to their outside-world clients.
type Vendors struct {
	byName map[string]ai.Vendor
}

// NewVendors builds a Vendors registry keyed by each vendor's Name. Nil
// entries and vendors with a blank name are ignored.
func NewVendors(vs ...ai.Vendor) Vendors {
	byName := make(map[string]ai.Vendor, len(vs))
	for _, v := range vs {
		if v == nil {
			continue
		}
		name := strings.TrimSpace(v.Name())
		if name == "" {
			continue
		}
		byName[name] = v
	}
	return Vendors{byName: byName}
}

// Lookup returns the registered AI vendor for name, or an error when name is
// empty or unknown. The zero value of Vendors reports every lookup as unknown.
func (v Vendors) Lookup(name string) (ai.Vendor, error) {
	if strings.TrimSpace(name) == "" {
		return nil, errors.New("ai vendor name is empty")
	}
	vendor, ok := v.byName[name]
	if !ok {
		return nil, fmt.Errorf("unknown ai vendor %q", name)
	}
	return vendor, nil
}
