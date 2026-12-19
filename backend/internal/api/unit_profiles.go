package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"

	"marmot/internal/serviceprofile"
)

type profileView struct {
	Revision string                 `json:"revision"`
	Profile  serviceprofile.Profile `json:"profile"`
}

func readProfile(dir, name string) (profileView, error) {
	var v profileView
	f, err := os.OpenInRoot(dir, name+".json")
	if errors.Is(err, os.ErrNotExist) {
		return v, nil
	}
	if err != nil {
		return v, err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, serviceprofile.Limit+1))
	if err != nil {
		return v, err
	}
	v.Profile, err = serviceprofile.Read(name, bytes.NewReader(b))
	v.Revision = fmt.Sprintf("%x", sha256.Sum256(b))
	return v, err
}

func saveProfile(dir, name string, p serviceprofile.Profile) (string, error) {
	b, err := json.Marshal(p)
	if err != nil || len(b) > serviceprofile.Limit {
		return "", errors.New("invalid size")
	}
	f, err := os.CreateTemp(dir, ".profile-*")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()
	if err := root.Rename(filepath.Base(f.Name()), name+".json"); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(b)), nil
}

func (s *Server) unitProfile(w http.ResponseWriter, r *http.Request, a *authCtx) {
	w.Header().Set("Cache-Control", "no-store")
	name := r.PathValue("name")
	u := s.units
	idx := slices.Index(u.names, name)
	if u.dir == "" || idx < 0 {
		writeError(w, 404, "unknown_unit", "profile editing unavailable")
		return
	}
	name = u.names[idx]
	if _, busy := u.busy.LoadOrStore(name, true); busy {
		writeError(w, 409, "busy", "operation in progress")
		return
	}
	defer u.busy.Delete(name)
	current, err := readProfile(u.dir, name)
	if err != nil {
		writeError(w, 500, "profile_read", "cannot read service profile")
		return
	}
	if r.Method == http.MethodPut || r.Method == http.MethodPost {
		var req profileView
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2*serviceprofile.Limit))
		dec.DisallowUnknownFields()
		if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF {
			writeError(w, 400, "bad_request", "invalid profile JSON")
			return
		}
		if req.Revision != current.Revision {
			writeError(w, 409, "profile_changed", "refresh profile before saving")
			return
		}
		if req.Profile.ID == "" {
			req.Profile.ID = current.Profile.ID
		}
		if err := req.Profile.Validate(name); err != nil {
			writeError(w, 400, "invalid_profile", err.Error())
			return
		}
		if r.Method == http.MethodPost {
			req.Profile.ID = ""
			writeJSON(w, http.StatusOK, req)
			return
		}
		rev, err := saveProfile(u.dir, name, req.Profile)
		if err != nil {
			writeError(w, 500, "profile_write", "cannot save service profile")
			return
		}
		current = profileView{rev, req.Profile}
		s.audit(r, a, "unit.profile.saved", name)
	}
	current.Profile.ID = ""
	writeJSON(w, 200, current)
}
