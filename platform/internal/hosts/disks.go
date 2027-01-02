package hosts

import (
	"fmt"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
)

// DiskNotes says, in words for a person, which of a server's file systems
// are full from the given part on. The room of the root file system is
// left out, because every page says that from the older facts, but not its
// room for files.
func DiskNotes(facts ops.SystemFacts, from float64) []string {
	var notes []string
	for _, d := range facts.Disks {
		if d.Total > 0 && d.Mount != "/" && float64(d.Used)/float64(d.Total) >= from {
			notes = append(notes, fmt.Sprintf("Its disk at %s is %d%% full, with %.1f GB free.", d.Mount, d.Used*100/d.Total, float64(d.Total-d.Used)/(1<<30)))
		}
		if d.Files > 0 && float64(d.FilesUsed)/float64(d.Files) >= from {
			notes = append(notes, fmt.Sprintf("Its disk at %s has room for only %d more files, however small. %d%% of its file entries are in use.",
				d.Mount, d.Files-d.FilesUsed, d.FilesUsed*100/d.Files))
		}
	}
	return notes
}
