package web

import (
	"maps"
	"reflect"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/orbelle/satelle/v2/cloud/blob"
	"github.com/orbelle/satelle/v2/cloud/machine"
	"github.com/orbelle/satelle/v2/cloud/pages"
)

func patternsOf(mux reflect.Value) (all []string) {
	index := mux.Elem().FieldByName("index")
	lists := []reflect.Value{index.FieldByName("multis")}
	for each := index.FieldByName("segments").MapRange(); each.Next(); {
		lists = append(lists, each.Value())
	}
	for _, list := range lists {
		for i := range list.Len() {
			all = append(all, list.Index(i).Elem().FieldByName("str").String())
		}
	}
	slices.Sort(all)
	return slices.Compact(all)
}

func RoutesOf(site Site) []string {
	all := slices.DeleteFunc(patternsOf(reflect.ValueOf(site.Handler)), func(pattern string) bool {
		return pattern == "GET "+pages.Root || pattern == "POST "+pages.Root
	})
	return append(all, patternsOf(reflect.ValueOf(site.web.pages).Elem().FieldByName("mux"))...)
}

func Calls() []string {
	return slices.DeleteFunc(patternsOf(reflect.ValueOf(machine.New(nil, nil, &blob.Store{})).FieldByName("ServeMux")), func(pattern string) bool { return pattern == "/" })
}

func Offered() (tools, parts, acts []string) {
	t := &toolbox{&web{}, mcp.NewServer(&mcp.Implementation{Name: "satelle"}, nil), map[string]bool{}, map[string]*old{}}
	t.fill()
	t.two()
	return slices.Sorted(maps.Keys(t.names)), partNames(), t.actNames()
}
