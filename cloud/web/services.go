package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"strconv"
	"unicode/utf8"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/service"
)

var errKey = cloud.Refuse(http.StatusUnauthorized, "this is not the key of a service, or it was replaced or taken away")

func (w *web) keyed(right string, do func(out http.ResponseWriter, r *http.Request, factory string) error) service.Do {
	return func(out http.ResponseWriter, r *http.Request) error {
		w.strict(out)
		of, err := w.store.Service(r.Context(), service.Bearer(r))
		if errors.Is(err, cloud.ErrNotFound) {
			out.Header().Set("WWW-Authenticate", "Bearer")
			return errKey
		}
		if err != nil {
			return err
		}
		if !of.In(of.Factory).May(right) {
			return cloud.Refuse(http.StatusForbidden, "the role of the service %s does not give it the right %s", of.Principal, right)
		}
		err = do(out, r.WithContext(context.WithValue(r.Context(), sessionKey{}, &session{Account: of.Account, service: of})), of.Factory)
		if errors.Is(err, cloud.ErrNotFound) {
			return errKey
		}
		return err
	}
}

func (w *web) post(out http.ResponseWriter, r *http.Request, factory string) error {
	body, err := io.ReadAll(http.MaxBytesReader(out, r.Body, written))
	if errors.As(err, new(*http.MaxBytesError)) {
		return cloud.Refuse(http.StatusRequestEntityTooLarge, "the post is larger than %d bytes", written)
	}
	if err != nil {
		return cloud.Refuse(http.StatusBadRequest, "the post cannot be read")
	}
	var p cloud.Post
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if !utf8.Valid(body) {
		return cloud.Refuse(http.StatusBadRequest, "the post is not in UTF-8")
	}
	if err := d.Decode(&p); err != nil {
		return cloud.Refuse(http.StatusBadRequest, "the post is not one JSON object with title, text, kind, mark, link, ends and from, each a text, and ends a time such as 2026-05-05T09:00:00Z: %v", err)
	}
	if err := p.Fault(); err != nil {
		return err
	}
	request, wait, err := w.pages.Post(r.Context(), factory, p)
	if err != nil {
		return err
	}
	if wait == 0 {
		service.Write(out, http.StatusOK, cloud.Posted{Request: request, Taken: p.Kind == cloud.KindWord})
		return nil
	}
	left := int(math.Ceil(wait.Seconds()))
	out.Header().Set("Retry-After", strconv.Itoa(left))
	fault := "this service started too many requests in an hour: this post was only counted, in the request that is named here"
	if p.Kind == cloud.KindWord {
		fault = "this service posted as much in an hour as a service may: this word was not kept, so post it again after that time"
	}
	service.Write(out, http.StatusTooManyRequests, cloud.Posted{Request: request, Wait: left, Fault: fault})
	return nil
}

func (w *web) became(out http.ResponseWriter, r *http.Request, factory string) error {
	became, err := w.pages.Became(r.Context(), factory, r.PathValue("request"))
	if err != nil {
		return err
	}
	service.Write(out, http.StatusOK, became)
	return nil
}
