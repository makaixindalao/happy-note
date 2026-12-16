package syncer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	quiet    = 15 * time.Second // after the last edit
	longest  = 2 * time.Minute  // while editing goes on
	interval = 5 * time.Minute  // to look for changes that edits here do not announce
	slowest  = 30 * time.Minute // between tries while it keeps failing
	peek     = 30 * time.Second // between asking a Happy Note server for edits made elsewhere
)

// plan decides when to sync next. It holds no clock, which keeps it testable.
type plan struct {
	last     time.Time // end of the last try, or of the last look that found nothing
	first    time.Time // first edit not synced
	latest   time.Time // newest edit seen
	seen     int64
	failures int
}

// due tells whether to sync now: at the start, to send edits, or to try again.
func (p *plan) due(now time.Time, edits, synced int64) bool {
	if edits != synced && edits != p.seen {
		p.seen, p.latest = edits, now
		if p.first.IsZero() {
			p.first = now
		}
	}
	if edits == synced {
		p.first = time.Time{}
	}
	if p.last.IsZero() {
		return true
	}
	if p.failures > 0 {
		return now.Sub(p.last) >= min(slowest, time.Minute<<min(p.failures-1, 8))
	}
	return !p.first.IsZero() && (now.Sub(p.latest) >= quiet || now.Sub(p.first) >= longest)
}

// idle tells whether it is time to look for changes that edits here do not
// announce: those of other devices, and those of other programs in the notes
// folder.
func (p *plan) idle(now time.Time) bool { return now.Sub(p.last) >= interval }

// looked records a look that found nothing to sync.
func (p *plan) looked(now time.Time) { p.last = now }

func (p *plan) done(now time.Time, ok bool) {
	p.last, p.first = now, time.Time{}
	if ok {
		p.failures = 0
	} else {
		p.failures++
	}
}

// Auto syncs in the background until ctx ends.
func (s *Syncer) Auto(ctx context.Context) {
	var p plan
	var peeked time.Time
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-s.wake:
			p = plan{last: time.Now()} // new settings: the page starts the first sync itself
			continue
		}
		s.mu.Lock()
		conf, hub := s.conf, s.hub
		on := conf.Auto && conf.Kind != "" && (conf.Kind != "host" || hub != nil)
		asking := s.status.State == "confirm" || s.status.State == "host"
		synced := s.synced
		s.mu.Unlock()
		if !on || asking {
			continue
		}
		now := time.Now()
		due := p.due(now, s.engine.Edits(), synced)
		if !due && p.failures == 0 {
			switch {
			case p.idle(now):
				peeked = now
				if due = s.changed(ctx, conf, hub); !due {
					p.looked(now)
				}
			case conf.Kind == "host" || conf.Kind == "server" && now.Sub(peeked) >= peek:
				// The data of a Happy Note server is close, or on this computer:
				// asking it often brings edits from elsewhere within moments.
				peeked = now
				due, _ = s.behind(ctx, conf, hub)
			}
		}
		if !due {
			continue
		}
		st := s.Sync(ctx, Answer{})
		p.done(time.Now(), st.State == "ok")
	}
}

// changed tells whether a sync would have anything to do: a file in the notes
// folder changed since the last sync, or another device synced since. When it
// cannot tell, it says yes, and the sync finds out.
func (s *Syncer) changed(ctx context.Context, conf Config, hub *Hub) bool {
	s.mu.Lock()
	here := s.here
	s.mu.Unlock()
	if sum, _, err := fingerprint(s.engine.Store.Data, time.Time{}); err != nil || sum != here {
		return true
	}
	behind, err := s.behind(ctx, conf, hub)
	return behind || err != nil
}

var errNeverSynced = errors.New("never synced with this place")

// behind tells whether another device has synced since this one did. It reads
// one small object: the name of the newest snapshot there.
func (s *Syncer) behind(ctx context.Context, conf Config, hub *Hub) (bool, error) {
	mine, err := os.ReadFile(filepath.Join(s.repoDir(), "refs", "latest-sync"))
	if errors.Is(err, fs.ErrNotExist) {
		return false, errNeverSynced
	}
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var latest []byte
	switch {
	case conf.Kind == "host" && hub != nil:
		latest, _, _, err = hub.get(ctx, "refs/latest", "")
	case conf.Kind == "server":
		latest, _, _, err = newRemote(conf.Server, http.DefaultTransport).get(ctx, "refs/latest", "")
	default:
		remote, closeRemote, cerr := connect(ctx, conf, hub)
		if cerr != nil {
			return false, cerr
		}
		defer closeRemote()
		latest, err = remote.DownloadObject("refs/latest")
	}
	if err != nil {
		return false, err
	}
	s.mu.Lock()
	known := s.there
	s.mu.Unlock()
	id := strings.TrimSpace(string(latest))
	return id != strings.TrimSpace(string(mine)) && id != known, nil
}

// fingerprint sums up a folder from its listing alone: the path, size and time
// of change of every file. fresh tells whether a file changed after since;
// times ahead of the clock do not count.
func fingerprint(dir string, since time.Time) (sum string, fresh bool, err error) {
	now := time.Now()
	h := sha256.New()
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		t := info.ModTime()
		fresh = fresh || !t.Before(since) && !t.After(now)
		fmt.Fprintf(h, "%s\x00%d\x00%d\n", filepath.ToSlash(rel), info.Size(), t.UnixNano())
		return nil
	})
	return hex.EncodeToString(h.Sum(nil)), fresh, err
}

// Last syncs edits that are left when the program ends.
func (s *Syncer) Last(ctx context.Context) {
	s.mu.Lock()
	on := s.conf.Auto && s.conf.Kind != "" && s.status.State != "confirm" && s.status.State != "host"
	synced := s.synced
	s.mu.Unlock()
	if on && s.engine.Edits() != synced {
		s.Sync(ctx, Answer{})
	}
}
