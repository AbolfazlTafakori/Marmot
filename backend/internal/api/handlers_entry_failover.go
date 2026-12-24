package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"marmot/internal/config"
)

type entryFailoverView struct {
	Records []entryFailoverRecord `json:"records"`
}

// entryFailoverRecord never carries the token back to the browser.
type entryFailoverRecord struct {
	Name               string              `json:"name"`
	CloudflareZone     string              `json:"cloudflareZone,omitempty"` // empty turns Cloudflare off
	CloudflareToken    string              `json:"cloudflareToken,omitempty"`
	CloudflareTokenSet bool                `json:"cloudflareTokenSet"`
	CloudflareAPI      string              `json:"cloudflareApi,omitempty"`
	WebhookURL         string              `json:"webhookUrl,omitempty"`
	Proxy              string              `json:"proxy,omitempty"`
	AfterSeconds       int                 `json:"afterSeconds"`
	BackSeconds        int                 `json:"backSeconds"`
	Entries            []failoverEntryView `json:"entries"`
}

type failoverEntryView struct {
	PeerID    string `json:"peerId"`
	Address   string `json:"address"`
	CheckPort uint16 `json:"checkPort"`
}

func entryFailoverFrom(c *config.Config) entryFailoverView {
	v := entryFailoverView{Records: []entryFailoverRecord{}}
	for i := range c.EntryFailover {
		f := &c.EntryFailover[i]
		r := entryFailoverRecord{
			Name: f.Name, CloudflareZone: f.CloudflareZone, CloudflareTokenSet: f.CloudflareTokenFile != "", CloudflareAPI: f.CloudflareAPI,
			WebhookURL: f.WebhookURL, Proxy: f.Proxy, AfterSeconds: int(f.After.D() / time.Second), BackSeconds: int(f.Back.D() / time.Second),
			Entries: []failoverEntryView{},
		}
		for _, e := range f.Entries {
			r.Entries = append(r.Entries, failoverEntryView(e))
		}
		v.Records = append(v.Records, r)
	}
	return v
}

func (s *Server) handleEntryFailoverGet(w http.ResponseWriter, _ *http.Request, _ *authCtx) {
	writeJSON(w, http.StatusOK, entryFailoverFrom(s.cfg.Node.Config()))
}

func (s *Server) handleEntryFailoverPut(w http.ResponseWriter, r *http.Request, a *authCtx) {
	var req entryFailoverView
	if !decodeJSON(w, r, &req) {
		return
	}
	for i := range req.Records {
		if strings.ContainsAny(strings.TrimSpace(req.Records[i].CloudflareToken), " \t\r\n") {
			s.writeConfigError(w, invalidField("cloudflareToken", "must be one word"))
			return
		}
	}
	old := map[string]bool{}
	loaded, _, err := s.mutateConfig(func(c *config.Config) error {
		saved := map[string]*config.EntryFailover{}
		for i := range c.EntryFailover {
			f := c.EntryFailover[i]
			saved[strings.ToLower(f.Name)] = &f
			old[f.CloudflareTokenFile] = true
		}
		var next []config.EntryFailover
		for i := range req.Records {
			q := &req.Records[i]
			f := config.EntryFailover{
				Name: q.Name, CloudflareZone: q.CloudflareZone, CloudflareAPI: q.CloudflareAPI, WebhookURL: q.WebhookURL, Proxy: q.Proxy,
				After: seconds(q.AfterSeconds), Back: seconds(q.BackSeconds),
			}
			for _, e := range q.Entries {
				f.Entries = append(f.Entries, config.FailoverEntry(e))
			}
			prev := saved[strings.ToLower(q.Name)]
			switch token := strings.TrimSpace(q.CloudflareToken); {
			case q.CloudflareZone == "":
			case token != "":
				// A new file each time, so a failed apply leaves the old one.
				file := filepath.Join(c.API.DataDir, "cloudflare-"+time.Now().UTC().Format("20060102150405.000000")+"-"+strconv.Itoa(i)+".token")
				if err := writeFileAtomic(file, []byte(token+"\n")); err != nil {
					return err
				}
				f.CloudflareTokenFile = filepath.ToSlash(file)
			case prev != nil && prev.CloudflareAPI == q.CloudflareAPI:
				f.CloudflareTokenFile = prev.CloudflareTokenFile
			default:
				// Also when the API address changed: a saved token must not
				// be sent to a place it was not entered for.
				return invalidField("cloudflareToken", "enter the token for "+q.Name)
			}
			next = append(next, f)
		}
		c.EntryFailover = next
		return nil
	})
	if err != nil {
		s.writeConfigError(w, err)
		return
	}
	for i := range loaded.Config.EntryFailover {
		delete(old, loaded.Config.EntryFailover[i].CloudflareTokenFile)
	}
	for file := range old {
		// Only files this handler made; the operator may keep one elsewhere.
		if name := filepath.Base(file); strings.HasPrefix(name, "cloudflare-") && strings.HasSuffix(name, ".token") {
			_ = os.Remove(file)
		}
	}
	s.audit(r, a, "entry_failover.update", "")
	writeJSON(w, http.StatusOK, entryFailoverFrom(loaded.Config))
}
