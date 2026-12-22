package server

import (
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/syncip/hop/internal/store"
)

var errDiskFull = errors.New("auf dem Server ist nicht genug Speicherplatz frei")

// diskCheckEvery is how many bytes of an upload are written between two checks of the free space.
const diskCheckEvery = 16 << 20

// checkSpace reports whether size more bytes fit into the user's quota and on the disk.
func (s *Server) checkSpace(userID string, size int64) error {
	size = max(size, 0) // unknown length: checked again while and after receiving
	if s.cfg.MaxUser > 0 {
		if _, used := s.st.Usage(userID); used+size > s.cfg.MaxUser {
			return store.ErrQuota
		}
	}
	return s.checkDisk(size)
}

func (s *Server) checkDisk(size int64) error {
	if s.cfg.MinFree <= 0 {
		return nil
	}
	// If the free space cannot be determined, uploads stay possible.
	if free, err := freeDisk(s.cfg.DataDir); err == nil && free-size < s.cfg.MinFree {
		return errDiskFull
	}
	return nil
}

// spaceError answers a request that was refused by checkSpace.
func (s *Server) spaceError(w http.ResponseWriter, err error) {
	msg := err.Error()
	if errors.Is(err, store.ErrQuota) {
		msg = fmt.Sprintf("Speicherplatz voll (max. %s pro Nutzer) – bitte zuerst etwas löschen", humanBytes(s.cfg.MaxUser))
	}
	httpError(w, http.StatusInsufficientStorage, msg)
}

// diskReader stops an upload when the disk runs low, e.g. because of parallel uploads.
type diskReader struct {
	r     io.Reader
	check func() error
	n     int64
}

func (d *diskReader) Read(b []byte) (int, error) {
	if d.n >= diskCheckEvery {
		d.n = 0
		if err := d.check(); err != nil {
			return 0, err
		}
	}
	n, err := d.r.Read(b)
	d.n += int64(n)
	return n, err
}
