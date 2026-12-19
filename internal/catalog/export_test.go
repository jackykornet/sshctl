package catalog

import (
	"github.com/sshctl/sshctl/internal/config"
	"github.com/sshctl/sshctl/internal/openssh"
)

// The catalog's tests are in package catalog_test, so they can use
// catalogtest; these expose the internals they replace or check.

// DisplayPath is displayPath.
var DisplayPath = displayPath

// FailHostBlockWrites makes c's every Host block write return err.
func FailHostBlockWrites(c *Catalog, err error) {
	c.saveHostBlock = func(string, openssh.Host) error { return err }
}

// FailConfigWrites makes c's every sshctl config write return err.
func FailConfigWrites(c *Catalog, err error) {
	c.saveConfig = func(string, *config.Config) error { return err }
}
