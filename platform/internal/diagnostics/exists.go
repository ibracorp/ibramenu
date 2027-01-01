package diagnostics

import "os"

func exists(name string) bool {
	_, err := os.Stat(name)
	return err == nil
}
