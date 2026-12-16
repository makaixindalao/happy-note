package server

import (
	"context"

	"happynote/kernel/internal/syncer"
)

func (s *Server) syncRoutes() error {
	sy, err := syncer.New(s.Engine, syncer.Events{
		Status: func(st syncer.Status) { s.hub.push(event{Cmd: "syncStatus", Data: st}, "") },
		Changed: func(changed, gone []string) {
			if len(gone) > 0 {
				s.hub.push(event{Cmd: "removeDoc", Data: obj{"ids": gone}}, "")
			}
			s.hub.push(event{Cmd: "reloadDocs", Data: obj{"ids": changed}}, "")
		},
	})
	if err != nil {
		return err
	}
	s.Sync = sy
	api(s, "sync/get", func(struct{}) (any, error) {
		return obj{"conf": sy.View(), "status": sy.Status(), "canHost": sy.Hosting()}, nil
	})
	api(s, "sync/set", func(q struct {
		Conf     syncer.Config `json:"conf"`
		Password string        `json:"password"`
	}) (any, error) {
		return nil, sy.Configure(q.Conf, q.Password)
	})
	// A sync goes on when the window that asked for it is closed.
	api(s, "sync/run", func(q syncer.Answer) (any, error) { return sy.Sync(context.Background(), q), nil })
	api(s, "sync/clean", func(struct{}) (any, error) {
		n, size, err := sy.Clean(context.Background())
		return obj{"objects": n, "size": humanSize(size)}, err
	})
	return nil
}
