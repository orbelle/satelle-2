package pages

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

const asksRemoval = "remove"

type removal struct {
	Title string
	Href  string
	Deed  *deed
}

func (p page) removal(m machine) *removal {
	if !p.Manages() || p.Account == nil {
		return nil
	}
	at := viewAt(atMachines, m.key())
	r := &removal{Title: fmt.Sprintf("Remove %s from %s?", m.Called, p.Name), Href: p.keeps(at)}
	if p.query.Get(asksRemoval) == "" {
		r.Href = p.keeps(at + "?" + asksRemoval + "=1")
		return r
	}
	r.Deed = &deed{Action: p.Base + at + "/remove", Token: p.Account.Form, Button: "Remove " + m.Called, Label: "Remove " + m.Called,
		Follows: "It leaves the list of machines and gets no work of this factory, and what it works on starts again on another machine. Its sign-in and its other factories stay as they are. To bring it back, run satelle join there."}
	return r
}

func (h *Pages) remove(w http.ResponseWriter, r *http.Request) error {
	number, _ := strings.CutPrefix(r.PathValue("key"), kindMachine+"-")
	host, err := strconv.ParseInt(number, 10, 64)
	if err != nil {
		return ErrNotFound
	}
	factory := r.PathValue("factory")
	if err := h.source.Remove(r.Context(), factory, host); err != nil {
		return err
	}
	http.Redirect(w, r, Address(factory)+atMachines, http.StatusSeeOther)
	return nil
}
