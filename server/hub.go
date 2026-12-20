package server

import (
	"log"
	"net/http"
	"os"

	"github.com/orbelle/satelle/v2/server/web"
)

func NewHub(cfg Config) (_ *Server, err error) {
	logger := cfg.Log
	if logger == nil {
		logger = log.New(os.Stderr, "", log.LstdFlags)
	}
	base, err := Base(cfg.BaseURL)
	if err != nil {
		return nil, err
	}
	if cfg.Factory != "" {
		if err := CheckSlug(cfg.Factory); err != nil {
			return nil, err
		}
	}
	a, err := assemble(cfg, logger, base, false)
	if err != nil {
		return nil, err
	}
	build := web.Build{Version: cfg.Version, Commit: cfg.Commit}.Resolved()
	mux := http.NewServeMux()
	a.health(HubName, build, cfg, logger).routes(mux)
	mux.Handle("GET "+InfoPath, a.srv.Metrics.Requests(serveInfo(HubName, build)))
	mux.Handle("/v1/", a.v1)
	if a.set != nil {
		mux.HandleFunc(HubPrefix+"{factory}/v1/", a.set.serveHub)
	}
	if a.claim != nil {
		logger.Printf("satelle-hub: the volume awaits its owner; the owner signs in at %s and seeds or inits through this hub", base)
	}
	a.srv.Handler = mux
	return a.srv, nil
}
