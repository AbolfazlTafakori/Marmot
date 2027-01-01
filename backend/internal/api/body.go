package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

// readBody returns a request body of at most limit bytes. A longer one is
// refused, never cut: what follows the cut could change what was meant. When
// it returns false the request has been answered.
func readBody(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, bool) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		writeTooLarge(w)
	case err != nil:
		writeError(w, http.StatusBadRequest, "bad_request", "could not read request body")
	default:
		return data, true
	}
	return nil, false
}

func writeTooLarge(w http.ResponseWriter) {
	writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "request body exceeds maximum allowed size")
}

var errTrailingData = errors.New("unexpected data after the JSON value")

// decodeOne reads exactly one JSON value from data into v. A strict decode
// also refuses unknown fields.
func decodeOne(data []byte, v any, strict bool) error {
	d := json.NewDecoder(bytes.NewReader(data))
	if strict {
		d.DisallowUnknownFields()
	}
	if err := d.Decode(v); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return errTrailingData
	}
	return nil
}

// decodeJSON reads a JSON body of at most maxBodyBytes into v.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	data, ok := readBody(w, r, maxBodyBytes)
	if !ok {
		return false
	}
	if err := decodeOne(data, v, false); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body: "+err.Error())
		return false
	}
	return true
}
