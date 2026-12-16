package server

import (
	"compress/gzip"
	"net/http"
)

// zipped compresses an answer, unless it is too small to gain from it. The
// first write decides, because answers are written in one go.
type zipped struct {
	http.ResponseWriter
	z *gzip.Writer
}

const worthZipping = 1400 // less fits in one packet anyway

func (w *zipped) Write(b []byte) (int, error) {
	if w.z == nil {
		if len(b) < worthZipping {
			return w.ResponseWriter.Write(b)
		}
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Set("Vary", "Accept-Encoding")
		w.z, _ = gzip.NewWriterLevel(w.ResponseWriter, gzip.BestSpeed)
	}
	return w.z.Write(b)
}

func (w *zipped) Close() error {
	if w.z == nil {
		return nil
	}
	return w.z.Close()
}
