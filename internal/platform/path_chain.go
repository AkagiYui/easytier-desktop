package platform

import "path/filepath"

// checkPathChain includes the anchor in the checks. Without an exact match
// for a pinned directory, all the ancestors up to the volume root are checked.
func checkPathChain(path, anchor string, strictLeaf bool, check func(string, bool) error) error {
	for {
		if err := check(path, strictLeaf); err != nil {
			return err
		}
		parent := filepath.Dir(path)
		if path == anchor || parent == path {
			return nil
		}
		path = parent
		strictLeaf = false
	}
}
