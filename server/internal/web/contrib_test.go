package web

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/jpeg"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"openplaces/internal/store"
)

type client struct {
	t     *testing.T
	h     http.Handler
	token string // device, or
	user  string // web session
	group string
}

func (c client) call(method, path, body string) *httptest.ResponseRecorder {
	c.t.Helper()
	prefix := "/api/v1"
	if c.token == "" {
		prefix = "/web/api/v1"
	}
	r := httptest.NewRequest(method, prefix+path, strings.NewReader(body))
	if c.token != "" {
		r.Header.Set("Authorization", "Bearer "+c.token)
	} else {
		asUser(r, c.user)
		r.Header.Set("Origin", "https://maps.example.org")
	}
	if c.group != "" {
		r.Header.Set("X-Forwarded-Groups", c.group)
	}
	return do(c.h, r)
}

func (c client) want(status int, method, path, body string, out any) *httptest.ResponseRecorder {
	c.t.Helper()
	w := c.call(method, path, body)
	if w.Code != status {
		c.t.Fatalf("%s %s: %d, want %d: %s", method, path, w.Code, status, w.Body)
	}
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			c.t.Fatal(err)
		}
	}
	return w
}

// send uploads data in pieces and returns the finished item.
func (c client) send(place int64, extra string, data []byte) store.Media {
	c.t.Helper()
	var u uploadAnswer
	c.want(201, "POST", "/places/"+jsonID(place)+"/uploads", `{"size":`+strconv.Itoa(len(data))+extra+`}`, &u)
	for at := 0; at < len(data); {
		n := min(len(data)-at, 5000)
		c.want(200, "PUT", "/uploads/"+u.ID+"?offset="+strconv.Itoa(at), string(data[at:at+n]), &u)
		at = int(u.Offset)
	}
	var m store.Media
	c.want(201, "POST", "/uploads/"+u.ID+"/finish", "", &m)
	return m
}

func contribSetup(t *testing.T) (s *Server, h http.Handler, alice, bob, admin client, place int64) {
	s, h = setup(t)
	s.contrib = newContrib(Config{DataDir: s.cfg.DataDir, AdminGroups: []string{"map-admins"},
		MediaFileMax: 10 << 20, MediaUserMax: 20 << 20, MediaTotalMax: 30 << 20})
	alice = client{t: t, h: h, token: newToken(t, s, "alice")}
	bob = client{t: t, h: h, user: "bob"}
	admin = client{t: t, h: h, user: "root", group: "people,map-admins"}
	ps, err := s.st.Search(context.Background(), store.SearchParams{Text: "pizza", Limit: 1})
	if err != nil || len(ps) != 1 {
		t.Fatal(err)
	}
	return s, h, alice, bob, admin, ps[0].ID
}

func jpegBytes() string {
	var b bytes.Buffer
	jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, 300, 200)), nil)
	return b.String()
}

func mediaFiles(t *testing.T, s *Server) (n int) {
	t.Helper()
	filepath.WalkDir(filepath.Join(s.cfg.DataDir, "media"), func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			n++
		}
		return nil
	})
	return n
}

func TestNotes(t *testing.T) {
	_, _, alice, bob, admin, place := contribSetup(t)
	at := "/places/" + jsonID(place)
	var open, private store.Note
	alice.want(201, "POST", at+"/notes", `{"text":" Good crust "}`, &open)
	alice.want(201, "POST", at+"/notes", `{"text":"Gift for Bob","visibility":"me"}`, &private)
	if open.Text != "Good crust" || open.Author != "alice" || open.Visibility || !private.Visibility {
		t.Fatalf("%+v %+v", open, private)
	}
	var c contributionsAnswer
	bob.want(200, "GET", at+"/contributions", "", &c)
	if len(c.Notes) != 1 || c.Notes[0].Mine || c.Admin {
		t.Fatalf("bob sees %+v", c)
	}
	alice.want(200, "GET", at+"/contributions", "", &c)
	if len(c.Notes) != 2 || !c.Notes[0].Mine {
		t.Fatalf("alice sees %+v", c)
	}
	var marks struct{ Places []store.PlaceMark }
	bob.want(200, "GET", "/contributions/in-bbox?bbox=-1,51,0.5,52", "", &marks)
	if len(marks.Places) != 1 || marks.Places[0].Notes != 1 {
		t.Fatalf("marks: %+v", marks)
	}

	for _, id := range []int64{open.ID, private.ID} {
		bob.want(404, "PATCH", "/notes/"+jsonID(id), `{"text":"changed"}`, nil)
		bob.want(404, "DELETE", "/notes/"+jsonID(id), "", nil)
	}
	alice.want(200, "PATCH", "/notes/"+jsonID(open.ID), `{"visibility":"me"}`, &open)
	if open.Text != "Good crust" || !open.Visibility {
		t.Fatalf("edited: %+v", open)
	}
	bob.want(200, "GET", at+"/contributions", "", &c)
	if len(c.Notes) != 0 {
		t.Fatal("a note made private still shows")
	}
	for _, body := range []string{`{"text":"  "}`, `{"text":"` + strings.Repeat("a", 2001) + `"}`, `{"text":"a","visibility":"all"}`, `x`} {
		alice.want(400, "POST", at+"/notes", body, nil)
	}
	alice.want(404, "POST", "/places/999999/notes", `{"text":"a"}`, nil)
	admin.want(204, "DELETE", "/notes/"+jsonID(open.ID), "", nil)
}

func TestAdminComesOnlyFromTheSignInProxy(t *testing.T) {
	s, h, alice, bob, _, place := contribSetup(t)
	var n store.Note
	alice.want(201, "POST", "/places/"+jsonID(place)+"/notes", `{"text":"mine"}`, &n)
	path := "/notes/" + jsonID(n.ID)
	// On /api/v1/ the proxy passes on any header a client makes up.
	phone := client{t: t, h: h, token: newToken(t, s, "bob"), group: "map-admins"}
	phone.want(404, "DELETE", path, "", nil)
	bob.group = "map-admins-2, xmap-admins"
	bob.want(404, "DELETE", path, "", nil)
	r := httptest.NewRequest("DELETE", "/web/api/v1"+path, nil) // not from the proxy
	r.Header.Set("X-Forwarded-Preferred-Username", "bob")
	r.Header.Set("X-Forwarded-Groups", "map-admins")
	r.Header.Set("Origin", "https://maps.example.org")
	if w := do(h, r); w.Code != 403 {
		t.Fatalf("direct request: %d", w.Code)
	}
	bob.group = "map-admins"
	r = asUser(httptest.NewRequest("DELETE", "/web/api/v1"+path, nil), "bob")
	r.Header.Set("X-Forwarded-Groups", "map-admins")
	r.Header.Set("Origin", "https://evil.example.net")
	if w := do(h, r); w.Code != 403 {
		t.Fatalf("cross-site: %d", w.Code)
	}
	bob.want(204, "DELETE", path, "", nil)
}

func TestMedia(t *testing.T) {
	s, _, alice, bob, admin, place := contribSetup(t)
	video, err := os.ReadFile("../media/testdata/phone.mp4")
	if err != nil {
		t.Fatal(err)
	}
	photo := alice.send(place, "", []byte(jpegBytes()))
	secret := alice.send(place, `,"visibility":"me"`, video)
	if photo.Type != "image/jpeg" || *photo.Width != 300 || secret.Width != nil || secret.Type != "video/mp4" || secret.HasThumb {
		t.Fatalf("%+v %+v", photo, secret)
	}
	if n := mediaFiles(t, s); n != 3 {
		t.Fatalf("%d files, want photo, preview and video", n)
	}

	w := bob.want(200, "GET", "/media/"+photo.ID, "", nil)
	for k, want := range map[string]string{"Content-Type": "image/jpeg", "X-Content-Type-Options": "nosniff",
		"Content-Security-Policy": "sandbox", "Cache-Control": "private, no-cache"} {
		if got := w.Header().Get(k); got != want {
			t.Errorf("%s: %q, want %q", k, got, want)
		}
	}
	bob.want(200, "GET", "/media/"+photo.ID+"/thumb", "", nil)
	// The private one doesn't exist for anybody else, not even for an admin.
	for _, c := range []client{bob, admin} {
		c.want(404, "GET", "/media/"+secret.ID, "", nil)
		c.want(404, "GET", "/media/"+secret.ID+"/thumb", "", nil)
		c.want(404, "PUT", "/media/"+secret.ID+"/thumb", jpegBytes(), nil)
	}
	bob.want(404, "PUT", "/media/"+photo.ID+"/thumb", jpegBytes(), nil)
	bob.want(404, "DELETE", "/media/"+photo.ID, "", nil)
	var c contributionsAnswer
	bob.want(200, "GET", "/places/"+jsonID(place)+"/contributions", "", &c)
	if len(c.Media) != 1 || strings.Contains(bob.call("GET", "/places/"+jsonID(place)+"/contributions", "").Body.String(), secret.ID) {
		t.Fatalf("bob sees %+v", c)
	}

	r := httptest.NewRequest("GET", "/api/v1/media/"+secret.ID, nil)
	r.Header.Set("Authorization", "Bearer "+alice.token)
	r.Header.Set("Range", "bytes=4-7")
	if w := do(alice.h, r); w.Code != 206 || w.Body.String() != "ftyp" {
		t.Fatalf("range: %d %q", w.Code, w.Body)
	}
	if w := do(alice.h, httptest.NewRequest("GET", "/api/v1/media/"+photo.ID, nil)); w.Code != 401 {
		t.Fatalf("without a token: %d", w.Code)
	}

	alice.want(415, "PUT", "/media/"+secret.ID+"/thumb", "<svg/>", nil)
	alice.want(200, "PUT", "/media/"+secret.ID+"/thumb", jpegBytes(), &secret)
	if !secret.HasThumb {
		t.Fatal("no preview")
	}
	alice.want(200, "GET", "/media/"+secret.ID+"/thumb", "", nil)

	admin.want(204, "DELETE", "/media/"+secret.ID, "", nil)
	alice.want(204, "DELETE", "/media/"+photo.ID, "", nil)
	alice.want(404, "GET", "/media/"+photo.ID, "", nil)
	if n := mediaFiles(t, s); n != 0 {
		t.Fatalf("%d files left", n)
	}
}

func TestMediaOnANoteFollowsIt(t *testing.T) {
	s, _, alice, bob, _, place := contribSetup(t)
	var n, other store.Note
	alice.want(201, "POST", "/places/"+jsonID(place)+"/notes", `{"text":"a","visibility":"me"}`, &n)
	bob.want(201, "POST", "/places/"+jsonID(place)+"/notes", `{"text":"b"}`, &other)
	alice.want(404, "POST", "/places/"+jsonID(place)+"/uploads", `{"size":5,"noteId":`+jsonID(other.ID)+`}`, nil)
	m := alice.send(place, `,"noteId":`+jsonID(n.ID), []byte(jpegBytes()))
	if !m.Visibility {
		t.Fatal("a photo on a private note must be private")
	}
	bob.want(404, "GET", "/media/"+m.ID, "", nil)
	alice.want(200, "PATCH", "/notes/"+jsonID(n.ID), `{"visibility":"everyone"}`, &n)
	if len(n.Media) != 1 {
		t.Fatalf("%+v", n)
	}
	bob.want(200, "GET", "/media/"+m.ID, "", nil)
	var u uploadAnswer
	alice.want(201, "POST", "/places/"+jsonID(place)+"/uploads", `{"size":10,"noteId":`+jsonID(n.ID)+`}`, &u)
	alice.want(200, "PUT", "/uploads/"+u.ID+"?offset=0", "12345", nil)
	alice.want(204, "DELETE", "/notes/"+jsonID(n.ID), "", nil)
	alice.want(404, "PUT", "/uploads/"+u.ID+"?offset=5", "12345", nil)
	bob.want(404, "GET", "/media/"+m.ID, "", nil)
	if n := mediaFiles(t, s); n != 0 {
		t.Fatalf("%d files left", n)
	}
}

func TestUploadRules(t *testing.T) {
	s, _, alice, bob, _, place := contribSetup(t)
	at := "/places/" + jsonID(place) + "/uploads"
	alice.want(413, "POST", at, `{"size":10485761}`, nil)
	alice.want(400, "POST", at, `{"size":0}`, nil)
	alice.want(404, "POST", "/places/999999/uploads", `{"size":10}`, nil)

	var u, state uploadAnswer
	data := jpegBytes()
	alice.want(201, "POST", at, `{"size":`+strconv.Itoa(len(data))+`}`, &u)
	piece := "/uploads/" + u.ID
	bob.want(404, "GET", piece, "", nil)
	bob.want(404, "PUT", piece+"?offset=0", "x", nil)
	bob.want(404, "POST", piece+"/finish", "", nil)
	bob.want(404, "DELETE", piece, "", nil)
	alice.want(200, "PUT", piece+"?offset=0", data[:100], nil)
	// The answer got lost and the phone sends the piece again: it learns where to go on.
	alice.want(409, "PUT", piece+"?offset=0", data[:100], &state)
	if state.Offset != 100 {
		t.Fatalf("%+v", state)
	}
	alice.want(409, "PUT", piece+"?offset=100", data[100:]+"too much", nil)
	alice.want(413, "PUT", piece+"?offset=100", strings.Repeat("x", chunkSize+1), nil)
	alice.want(409, "POST", piece+"/finish", "", nil)
	alice.want(200, "GET", piece, "", &state)
	if state.Offset != 100 {
		t.Fatalf("%+v", state)
	}
	alice.want(200, "PUT", piece+"?offset=100", data[100:], nil)
	var m, again store.Media
	alice.want(201, "POST", piece+"/finish", "", &m)
	alice.want(200, "POST", piece+"/finish", "", &again)
	if m.ID != u.ID || again.ID != m.ID {
		t.Fatalf("%+v %+v", m, again)
	}

	// A file of the wrong kind is gone at once, whatever it calls itself.
	alice.want(201, "POST", at, `{"size":6}`, &u)
	alice.want(200, "PUT", "/uploads/"+u.ID+"?offset=0", "<html>", nil)
	alice.want(415, "POST", "/uploads/"+u.ID+"/finish", "", nil)
	alice.want(404, "GET", "/uploads/"+u.ID, "", nil)

	// Room is reserved when an upload starts.
	alice.want(201, "POST", at, `{"size":10000000}`, &u)
	alice.want(201, "POST", at, `{"size":10000000}`, nil)
	alice.want(507, "POST", at, `{"size":10000000}`, nil)
	alice.want(204, "DELETE", "/uploads/"+u.ID, "", nil)
	alice.want(201, "POST", at, `{"size":10000000}`, nil)
	bob.want(201, "POST", at, `{"size":10000000}`, nil)
	bob.want(507, "POST", at, `{"size":10000000}`, nil) // the server's limit, not bob's
	if n := mediaFiles(t, s); n != 2 {
		t.Fatalf("%d files, want the photo and its preview", n)
	}
}

func TestLeftoversAreRemoved(t *testing.T) {
	s, _, alice, _, _, place := contribSetup(t)
	m := alice.send(place, "", []byte(jpegBytes()))
	var u uploadAnswer
	alice.want(201, "POST", "/places/"+jsonID(place)+"/uploads", `{"size":10}`, &u)
	alice.want(200, "PUT", "/uploads/"+u.ID+"?offset=0", "12345", nil)
	// A crash between moving a cleaned file into place and storing it.
	os.MkdirAll(s.contrib.item(u.ID), 0o700)
	os.WriteFile(filepath.Join(s.contrib.item(u.ID), "file"), []byte("x"), 0o600)
	// A crash between deleting a row and its files.
	if _, err := s.st.DeleteMedia(context.Background(), "alice", m.ID, false); err != nil {
		t.Fatal(err)
	}
	if n := mediaFiles(t, s); n != 4 {
		t.Fatalf("%d files", n)
	}
	s.dropStaleUploads(context.Background(), time.Now().Add(-time.Hour)) // too fresh
	s.emptyTrash()
	if n := mediaFiles(t, s); n != 2 {
		t.Fatalf("%d files, want those of the running upload", n)
	}
	s.dropStaleUploads(context.Background(), time.Now().Add(time.Hour))
	s.emptyTrash()
	if n := mediaFiles(t, s); n != 0 {
		t.Fatalf("%d files left", n)
	}
}

func TestContributionsArePushedToThoseWhoMaySeeThem(t *testing.T) {
	s, _, alice, _, _, place := contribSetup(t)
	mine, stop := s.col.Subscribe("alice", false)
	defer stop()
	other, stop2 := s.col.Subscribe("bob", false)
	defer stop2()
	alice.want(201, "POST", "/places/"+jsonID(place)+"/notes", `{"text":"a","visibility":"me"}`, nil)
	if len(mine) != 1 || len(other) != 0 {
		t.Fatalf("private note: %d %d", len(mine), len(other))
	}
	alice.want(201, "POST", "/places/"+jsonID(place)+"/notes", `{"text":"a"}`, nil)
	if len(mine) != 2 || len(other) != 1 {
		t.Fatalf("open note: %d %d", len(mine), len(other))
	}
}
