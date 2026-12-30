// vendor.go is the one place behind the front door that knows which AI
// vendors zk has rooms for.

package ai

import (
	"fmt"

	"github.com/spacelions/zhongkui/internal/ai/internal/agy"
)

func checkVendor(vendor string) error {
	switch vendor {
	case agy.VendorName:
		return nil
	default:
		return fmt.Errorf("%w: %q", ErrVendor, vendor)
	}
}
