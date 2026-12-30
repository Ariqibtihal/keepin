package pictures

import (
	"os"
	"path/filepath"

	"keepin.my.id/desktop/internal/owned"
)

// Backdrop keeps the user's picture for the background, one file in the data
// folder.
type Backdrop struct {
	ledger  *owned.Ledger
	replace func(src, dst string) error
}

const backdropFile = "backdrop.jpg"

// NewBackdrop keeps it in the ledger's data folder, as New does.
func NewBackdrop(l *owned.Ledger, replace func(src, dst string) error) *Backdrop {
	return &Backdrop{l, replace}
}

// Get returns the picture as its file has it, nil while there is none.
func (b *Backdrop) Get() []byte {
	data, _ := os.ReadFile(filepath.Join(b.ledger.Dir(), backdropFile))
	return data
}

// Put keeps a picture in place of the one before.
func (b *Backdrop) Put(data []byte) error {
	return b.ledger.WriteFile(backdropFile, data, b.replace)
}
