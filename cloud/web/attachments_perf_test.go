//go:build perf

package web_test

import (
	"fmt"
	"net/http"
	"runtime"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

func TestAnUploadDoesNotFillTheMemoryOfTheServer(t *testing.T) {
	c := newFiles(t)
	page, action := c.reply()
	inUse := func() int64 {
		var m runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&m)
		return int64(m.HeapAlloc)
	}
	before, received := inUse(), int64(0)
	c.Store.Fail(func(string, int) bool {
		received = inUse()
		return true
	})
	var files []browsertest.File
	for i := range cloud.AttachmentsMost {
		files = append(files, long(fmt.Sprintf("%d.zip", i), cloud.AttachmentMost))
	}
	c.sentNothing("an upload that the store refuses", c.uploads(page, action, files...), http.StatusBadGateway, "nothing was sent")
	if grown := received - before; received == 0 || grown > cloud.AttachmentMost {
		t.Errorf("with %d MiB received the server holds %d MiB more in its memory", cloud.AttachmentsMost*cloud.AttachmentMost>>20, grown>>20)
	}
}
