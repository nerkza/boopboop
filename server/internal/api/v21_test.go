package api

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/chrisgreg/boop/server/internal/projects"
)

func (e *env) postEvent(key string, body map[string]string) map[string]any {
	e.t.Helper()
	r := e.do("POST", "/api/v1/events", key, body)
	if r.status != 201 {
		e.t.Fatalf("post event: %d %s", r.status, r.raw)
	}
	return r.body
}

func groupedRows(t *testing.T, r resp) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	for _, x := range r.body["events"].([]any) {
		ev := x.(map[string]any)
		out[ev["group_key"].(string)] = ev
	}
	return out
}

func TestGroupKeyListingFilterAndReadAll(t *testing.T) {
	e := newEnv(t)
	p1, k1 := e.createProject("Uini")
	_, k2 := e.createProject("Infra")
	// Timestamped fingerprints that never repeat, grouped by an explicit group_key.
	for _, fp := range []string{"mc:signup:2026-12-12 13:47:33", "mc:signup:2026-12-12 13:48:01", "mc:signup:2026-12-12 13:49:10"} {
		e.postEvent(k1, map[string]string{"title": "New signup", "fingerprint": fp, "group_key": "signups"})
	}
	// No fingerprint: grouped on source|type|title.
	first := e.postEvent(k1, map[string]string{"title": "Low fuel", "source": "petrolpal", "type": "alert"})
	e.postEvent(k1, map[string]string{"title": "Low fuel", "source": "petrolpal", "type": "alert", "level": "warning"})
	// Fingerprinted without group_key: grouped on the fingerprint.
	e.postEvent(k1, map[string]string{"title": "KeyError", "fingerprint": "keyerror", "level": "error"})
	e.postEvent(k1, map[string]string{"title": "KeyError again", "fingerprint": "keyerror", "level": "critical"})
	e.postEvent(k2, map[string]string{"title": "New signup", "group_key": "signups"})

	if first["group_key"] != "petrolpal|alert|Low fuel" {
		t.Errorf("ingest response group_key = %v", first["group_key"])
	}
	// Read one Low fuel occurrence so the group has 1 unread of 2.
	if r := e.do("POST", "/api/v1/events/"+first["id"].(string)+"/read", "", nil); r.status != 200 {
		t.Fatalf("mark read: %d %s", r.status, r.raw)
	}

	r := e.do("GET", "/api/v1/events?grouped=true&project="+p1, "", nil)
	rows := groupedRows(t, r)
	if len(rows) != 3 {
		t.Fatalf("grouped rows = %d, want 3: %s", len(rows), r.raw)
	}
	for key, want := range map[string][2]float64{"signups": {3, 3}, "petrolpal|alert|Low fuel": {2, 1}, "keyerror": {2, 2}} {
		g, ok := rows[key]["group"].(map[string]any)
		if !ok {
			t.Fatalf("%s: no group: %v", key, rows[key])
		}
		if g["count"] != want[0] || g["unread"] != want[1] {
			t.Errorf("%s: count %v unread %v, want %v", key, g["count"], g["unread"], want)
		}
	}
	if rows["petrolpal|alert|Low fuel"]["level"] != "warning" {
		t.Errorf("group head should be the latest occurrence: %v", rows["petrolpal|alert|Low fuel"])
	}

	// group_key filter (drill-down).
	r = e.do("GET", "/api/v1/events?project="+p1+"&group_key=signups", "", nil)
	if n := len(r.body["events"].([]any)); n != 3 {
		t.Errorf("group_key filter: %d events, want 3", n)
	}

	// Level lists.
	r = e.do("GET", "/api/v1/events?project="+p1+"&level=error,critical", "", nil)
	if n := len(r.body["events"].([]any)); n != 2 {
		t.Errorf("level=error,critical: %d events, want 2", n)
	}
	r = e.do("GET", "/api/v1/events?project="+p1+"&level=error", "", nil)
	if n := len(r.body["events"].([]any)); n != 1 {
		t.Errorf("level=error: %d events, want 1", n)
	}
	for _, bad := range []string{"bogus", "error,bogus"} {
		if r := e.do("GET", "/api/v1/events?level="+bad, "", nil); r.status != 422 {
			t.Errorf("level=%s: status %d, want 422", bad, r.status)
		}
	}

	// unread-count by_level: all five keys.
	r = e.do("GET", "/api/v1/events/unread-count", "", nil)
	byLevel := r.body["by_level"].(map[string]any)
	want := map[string]float64{"info": 4, "success": 0, "warning": 1, "error": 1, "critical": 1}
	if len(byLevel) != 5 {
		t.Errorf("by_level keys: %v", byLevel)
	}
	for l, n := range want {
		if byLevel[l] != n {
			t.Errorf("by_level[%s] = %v, want %v (%s)", l, byLevel[l], n, r.raw)
		}
	}
	if _, ok := r.body["by_project"]; !ok || r.body["unread_count"] != float64(7) {
		t.Errorf("unread-count kept fields: %s", r.raw)
	}

	// read-all by group_key needs a project and marks only that group.
	if r := e.do("POST", "/api/v1/events/read-all", "", map[string]string{"group_key": "signups"}); r.status != 422 {
		t.Errorf("read-all group_key without project: %d, want 422", r.status)
	}
	r = e.do("POST", "/api/v1/events/read-all", "", map[string]string{"project_id": p1, "group_key": "signups"})
	if r.status != 200 || r.body["updated"] != float64(3) {
		t.Fatalf("read-all group_key: %d %s", r.status, r.raw)
	}
	// The other project's "signups" group stays unread.
	r = e.do("GET", "/api/v1/events?grouped=true&unread=true", "", nil)
	rows = groupedRows(t, r)
	if s, ok := rows["signups"]; !ok || s["project_name"] != "Infra" {
		t.Errorf("other project's signups should stay unread: %s", r.raw)
	}

	// Blank values are rejected, never read as "everything".
	for _, body := range []map[string]string{{"level": " "}, {"group_key": "   "}} {
		if r := e.do("POST", "/api/v1/events/read-all", "", body); r.status != 422 {
			t.Errorf("read-all %v: %d, want 422", body, r.status)
		}
	}
	// read-all with a level list.
	if r := e.do("POST", "/api/v1/events/read-all", "", map[string]string{"level": "error,bogus"}); r.status != 422 {
		t.Errorf("read-all bad level list: %d, want 422", r.status)
	}
	r = e.do("POST", "/api/v1/events/read-all", "", map[string]string{"level": "error,critical"})
	if r.status != 200 || r.body["updated"] != float64(2) {
		t.Errorf("read-all level list: %d %s", r.status, r.raw)
	}
}

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func (e *env) rawDo(method, path string, body []byte, hdr map[string]string) (*http.Response, []byte) {
	e.t.Helper()
	req, _ := http.NewRequest(method, e.srv.URL+path, bytes.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res, b
}

func TestProjectLogos(t *testing.T) {
	e := newEnv(t)
	pid, key := e.createProject("Uini")
	png64 := pngBytes(t, 64, 64)

	// Unknown project and no logo.
	if r := e.do("PUT", "/api/v1/projects/prj_nope/logo", "", string(png64)); r.status != 404 {
		t.Errorf("PUT unknown project: %d", r.status)
	}
	if r := e.do("GET", "/api/v1/projects/"+pid+"/logo", "", nil); r.status != 404 {
		t.Errorf("GET without logo: %d", r.status)
	}
	if r := e.do("GET", "/api/v1/projects/"+pid, "", nil); r.body["logo_version"] != "" {
		t.Errorf("logo_version before upload = %v", r.body["logo_version"])
	}

	// Wrong types: GIF, text claiming to be PNG.
	var gifBuf bytes.Buffer
	_ = gif.Encode(&gifBuf, image.NewPaletted(image.Rect(0, 0, 8, 8), []color.Color{color.Black, color.White}), nil)
	if res, b := e.rawDo("PUT", "/api/v1/projects/"+pid+"/logo", gifBuf.Bytes(), map[string]string{"Content-Type": "image/png"}); res.StatusCode != 422 {
		t.Errorf("GIF: %d %s", res.StatusCode, b)
	}
	if res, b := e.rawDo("PUT", "/api/v1/projects/"+pid+"/logo", []byte("<svg>not an image</svg>"), map[string]string{"Content-Type": "image/png"}); res.StatusCode != 422 {
		t.Errorf("text as PNG: %d %s", res.StatusCode, b)
	}
	// Too many pixels.
	if res, b := e.rawDo("PUT", "/api/v1/projects/"+pid+"/logo", pngBytes(t, 1025, 10), nil); res.StatusCode != 422 || !strings.Contains(string(b), "1024") {
		t.Errorf("1025 px wide: %d %s", res.StatusCode, b)
	}
	// Too large: a valid PNG header padded past 512 KiB.
	big := append(append([]byte{}, png64...), make([]byte, projects.MaxLogoBytes)...)
	if res, b := e.rawDo("PUT", "/api/v1/projects/"+pid+"/logo", big, nil); res.StatusCode != 413 {
		t.Errorf("too large: %d %s", res.StatusCode, b)
	}

	// PNG upload.
	res, b := e.rawDo("PUT", "/api/v1/projects/"+pid+"/logo", png64, map[string]string{"Content-Type": "application/octet-stream"})
	if res.StatusCode != 200 {
		t.Fatalf("PNG upload: %d %s", res.StatusCode, b)
	}
	v := projects.LogoVersion(png64)
	if len(v) != 16 || !strings.Contains(string(b), `"logo_version":"`+v+`"`) {
		t.Errorf("upload response logo_version (want %s): %s", v, b)
	}
	if r := e.do("GET", "/api/v1/projects", "", nil); !strings.Contains(string(r.raw), `"logo_version":"`+v+`"`) {
		t.Errorf("project list lacks logo_version: %s", r.raw)
	}
	ev := e.postEvent(key, map[string]string{"title": "hi"})
	if ev["project_logo_version"] != v {
		t.Errorf("event project_logo_version = %v, want %s", ev["project_logo_version"], v)
	}

	// Fetch with ?v= is immutable; without it no-cache. Both carry ETag and nosniff.
	res, b = e.rawDo("GET", "/api/v1/projects/"+pid+"/logo?v="+v, nil, nil)
	if res.StatusCode != 200 || !bytes.Equal(b, png64) || res.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("GET ?v: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
	if cc := res.Header.Get("Cache-Control"); cc != "private, max-age=31536000, immutable" {
		t.Errorf("GET ?v Cache-Control = %q", cc)
	}
	if res.Header.Get("ETag") != `"`+v+`"` || res.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("GET ?v headers: %v", res.Header)
	}
	res, _ = e.rawDo("GET", "/api/v1/projects/"+pid+"/logo", nil, nil)
	if cc := res.Header.Get("Cache-Control"); res.StatusCode != 200 || cc != "private, no-cache" {
		t.Errorf("GET without v: %d %q", res.StatusCode, cc)
	}
	res, _ = e.rawDo("GET", "/api/v1/projects/"+pid+"/logo", nil, map[string]string{"If-None-Match": `"` + v + `"`})
	if res.StatusCode != 304 {
		t.Errorf("conditional GET: %d, want 304", res.StatusCode)
	}

	// JPEG replaces it.
	var jb bytes.Buffer
	_ = jpeg.Encode(&jb, image.NewRGBA(image.Rect(0, 0, 1024, 1024)), nil)
	res, b = e.rawDo("PUT", "/api/v1/projects/"+pid+"/logo", jb.Bytes(), nil)
	if res.StatusCode != 200 || !strings.Contains(string(b), projects.LogoVersion(jb.Bytes())) {
		t.Fatalf("JPEG upload: %d %s", res.StatusCode, b)
	}
	res, _ = e.rawDo("GET", "/api/v1/projects/"+pid+"/logo", nil, nil)
	if res.Header.Get("Content-Type") != "image/jpeg" {
		t.Errorf("JPEG content type = %q", res.Header.Get("Content-Type"))
	}

	// Delete.
	r := e.do("DELETE", "/api/v1/projects/"+pid+"/logo", "", nil)
	if r.status != 200 || r.body["logo_version"] != "" {
		t.Errorf("DELETE logo: %d %s", r.status, r.raw)
	}
	if r := e.do("GET", "/api/v1/projects/"+pid+"/logo", "", nil); r.status != 404 {
		t.Errorf("GET after delete: %d", r.status)
	}

	// Project delete cascades to the logo.
	if res, _ := e.rawDo("PUT", "/api/v1/projects/"+pid+"/logo", png64, nil); res.StatusCode != 200 {
		t.Fatal("re-upload failed")
	}
	if r := e.do("DELETE", "/api/v1/projects/"+pid, "", nil); r.status != 204 {
		t.Fatalf("delete project: %d", r.status)
	}
	var n int
	if err := e.server.DB.QueryRow(`SELECT COUNT(*) FROM project_logos`).Scan(&n); err != nil || n != 0 {
		t.Errorf("logos after project delete = %d (%v)", n, err)
	}
}
