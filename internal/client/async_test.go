package client

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCreateAndFind(t *testing.T) {
	for _, test := range []struct {
		name, postBody, after, wantID, wantError string
	}{
		{"empty accepted", "", `{"data":[{"id":"3","attributes":{"name":"new"}}]}`, "3", ""},
		{"acknowledged", `{"message":"queued"}`, `{"data":[{"id":"3","attributes":{"name":"new"}}]}`, "3", ""},
		{"direct identifier", `{"data":{"id":"7"}}`, "", "7", ""},
		{"existing identifier", `{"data":{"id":"1"}}`, "", "", "existing identifier"},
		{"ambiguous", "", `{"data":[{"id":"3","attributes":{"name":"new"}},{"id":"4","attributes":{"name":"new"}}]}`, "", "multiple new"},
		{"missing id", "", `{"data":[{"attributes":{"name":"new"}}]}`, "", "missing identifier"},
		{"decode", "", `{"data":[{"id":"3","attributes":{"name":false}}]}`, "", "unexpected Forge response type"},
		{"read failure", "", `{"data":{}}`, "", "expected"},
	} {
		t.Run(test.name, func(t *testing.T) {
			posts, lists := 0, 0
			c := newServer(t, &recorded{}, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					if lists != 1 || posts != 0 {
						t.Errorf("creation sent before baseline or more than once")
					}
					posts++
					w.WriteHeader(http.StatusAccepted)
					_, _ = io.WriteString(w, test.postBody)
					return
				}
				if r.URL.Query().Get(cursorKey) == "more" {
					_, _ = io.WriteString(w, test.after)
					return
				}
				lists++
				if lists <= 2 {
					// The first post-write read still sees only the pre-existing item.
					_, _ = io.WriteString(w, `{"data":[{"id":"1","attributes":{"name":"new"}}]}`)
					return
				}
				_, _ = io.WriteString(w, `{"data":[{"id":"1","attributes":{"name":"new"}},{"id":"2","attributes":{"name":"other"}}],"meta":{"next_cursor":"more"}}`)
			})
			c.pollInterval = time.Millisecond
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			id, err := c.CreateAndFind(ctx, "/items", map[string]string{"name": "new"}, func(item RawResource) (bool, error) {
				var attrs struct {
					Name string `json:"name"`
				}
				err := item.Decode(&attrs)
				return attrs.Name == "new", err
			})
			if id != test.wantID || posts != 1 || test.wantError == "" && err != nil || test.wantError != "" && (err == nil || !strings.Contains(err.Error(), test.wantError)) {
				t.Fatalf("id=%q err=%v posts=%d lists=%d", id, err, posts, lists)
			}
			if test.wantID == "7" && lists != 1 {
				t.Fatalf("unnecessary post-write list despite returned id")
			}
		})
	}
}

func TestCreateAndFindRequiresBaselineAndHonorsCancellation(t *testing.T) {
	for _, baseline := range []string{`{"data":[{}]}`, `{"data":null}`, `{"data":[]}`} {
		posts := 0
		ctx, cancel := context.WithCancel(t.Context())
		c := newServer(t, &recorded{}, func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				posts++
				w.WriteHeader(http.StatusAccepted)
				return
			}
			if posts > 0 {
				cancel()
			}
			_, _ = io.WriteString(w, baseline)
		})
		_, err := c.CreateAndFind(ctx, "/items", nil, func(RawResource) (bool, error) { return true, nil })
		cancel()
		if err == nil || baseline == `{"data":[]}` && (!errors.Is(err, context.Canceled) || posts != 1) || baseline != `{"data":[]}` && posts != 0 {
			t.Fatalf("baseline %s: %v (%d posts)", baseline, err, posts)
		}
	}
}

func TestDeleteAndWait(t *testing.T) {
	for _, status := range []int{202, 204, 404, 403} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			deletes, reads := 0, 0
			c := newServer(t, &recorded{}, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodDelete {
					deletes++
					w.WriteHeader(status)
					return
				}
				reads++
				if reads == 1 {
					_, _ = io.WriteString(w, `{"data":{"id":"10"}}`)
					return
				}
				w.WriteHeader(404)
			})
			c.pollInterval = time.Millisecond
			err := c.DeleteAndWait(t.Context(), "/items/10")
			if (err != nil) != (status == 403) || deletes != 1 || status == 202 && reads != 2 || status != 202 && reads != 0 {
				t.Fatalf("deletes=%d reads=%d err=%v", deletes, reads, err)
			}
		})
	}
}

func TestWaitForDoesNotRepeatTerminalErrors(t *testing.T) {
	c := New("", "")
	calls := 0
	want := errors.New("terminal")
	err := c.WaitFor(t.Context(), func() (bool, error) {
		calls++
		return false, want
	})
	if calls != 1 || !errors.Is(err, want) {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
}

func TestRateLimitRetriesOnlyReadsAndBoundsWaits(t *testing.T) {
	for _, method := range []string{"GET", "PUT", "DELETE", "POST"} {
		t.Run(method, func(t *testing.T) {
			calls := 0
			c := newServer(t, &recorded{}, func(w http.ResponseWriter, r *http.Request) {
				calls++
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(429)
				_, _ = io.WriteString(w, `{"error":"password-value"}`)
			})
			_, _, err := c.do(t.Context(), method, "/items?filter[name]=token-value", nil)
			want := 1
			if method == "GET" {
				want = 3
			}
			if err == nil || calls != want || strings.Contains(err.Error(), "value") || !strings.Contains(err.Error(), "429") {
				t.Fatalf("attempts=%d err=%v", calls, err)
			}
		})
	}
	now := time.Unix(1600000000, 0).UTC()
	for _, test := range []struct {
		header, value string
		seconds       int
	}{
		{"Retry-After", "6", 6},
		{"Retry-After", now.Add(8 * time.Second).Format(http.TimeFormat), 8},
		{"X-RateLimit-Reset", "1600000030", 30},
		{"Retry-After", "invalid", 2},
	} {
		h := http.Header{}
		h.Set(test.header, test.value)
		if got := retryDelay(h, now, 1); got != time.Duration(test.seconds)*time.Second {
			t.Errorf("delay=%v for %v", got, h)
		}
	}
}

func TestRequestGuards(t *testing.T) {
	calls := 0
	c := newServer(t, &recorded{}, func(w http.ResponseWriter, r *http.Request) {
		calls++
		http.Redirect(w, r, "/other?leak=password", http.StatusTemporaryRedirect)
	})
	for _, path := range []string{"//other.test/x", "https://other.test/x", "/orgs/%2e%2e/user", "/api#other"} {
		if _, err := c.Get(t.Context(), path, nil); err == nil {
			t.Errorf("accepted %q", path)
		}
	}
	if _, err := c.Get(t.Context(), "/redirect", nil); err == nil || !strings.Contains(err.Error(), "307") || calls != 1 {
		t.Errorf("redirect calls=%d err=%v", calls, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := pause(ctx, time.Minute); !errors.Is(err, context.Canceled) {
		t.Fatalf("retry was not cancelled: %v", err)
	}
}
func TestCreateAndFindSerializesByCollection(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	// Both keys have the same externally visible name. Identification of
	// the first POST is deliberately delayed until another caller is waiting.
	waiting, release := make(chan struct{}), make(chan struct{})
	var posted atomic.Int32
	var once sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /other":
			_, _ = io.WriteString(w, `{"data":[]}`)
		case "POST /other":
			_, _ = io.WriteString(w, `{"data":{"id":"99"}}`)
		case "POST /keys":
			posted.Add(1)
			w.WriteHeader(http.StatusAccepted)
		case "GET /keys":
			if posted.Load() > 0 {
				once.Do(func() { close(waiting) })
				select {
				case <-release:
				case <-ctx.Done():
					w.WriteHeader(408)
					return
				}
			}
			items := make([]string, posted.Load())
			for i := range items {
				items[i] = `{"id":"` + strconv.Itoa(i+1) + `","attributes":{"name":"shared","user":"forge"}}`
			}
			_, _ = io.WriteString(w, `{"data":[`+strings.Join(items, ",")+`]}`)
		default:
			t.Error("unexpected request during concurrent creation")
			w.WriteHeader(400)
		}
	}))
	defer server.Close()
	c := New(server.URL, "mock")
	c.pollInterval = time.Millisecond
	match := func(RawResource) (bool, error) { return true, nil }
	type outcome struct {
		id  string
		err error
	}
	create := func(key string) <-chan outcome {
		result := make(chan outcome, 1)
		go func() {
			id, err := c.CreateAndFind(ctx, "/keys", map[string]string{"name": "shared", "user": "forge", "key": key}, match)
			result <- outcome{id, err}
		}()
		return result
	}
	first := create("first")
	select {
	case <-waiting:
	case <-ctx.Done():
		t.Fatal("creation did not reach readback")
	}
	second := create("second")
	other, err := c.CreateAndFind(ctx, "/other", nil, match)
	if err != nil || other != "99" {
		t.Error("another collection was blocked by the first")
	}
	short, stop := context.WithTimeout(ctx, 25*time.Millisecond)
	defer stop()
	if _, err := c.CreateAndFind(short, "/keys", nil, match); !errors.Is(err, context.DeadlineExceeded) {
		t.Error("caller waiting for a collection could not cancel")
	}
	close(release)
	a, b := <-first, <-second
	if a.err != nil || b.err != nil || a.id != "1" || b.id != "2" || posted.Load() != 2 {
		t.Fatalf("unexpected results for concurrent requests: %v %v, %d writes", a, b, posted.Load())
	}
}

func TestInterruptedReadServerErrors(t *testing.T) {
	for status := 499; status <= 600; status++ {
		for _, method := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
			err := &APIError{Method: method, StatusCode: status}
			if InterruptedRead(err) != (method == "GET" && status >= 500 && status < 600) {
				t.Fatalf("unexpected interruption classification for %s %d", method, status)
			}
		}
	}
}

func TestNonstandardStatusMessage(t *testing.T) {
	err := &APIError{Method: "GET", Path: "/servers/9?include=tags", StatusCode: 599}
	if got := err.Error(); got != "forge API GET /servers/9: status 599" {
		t.Errorf("unexpected API diagnostic %q", got)
	}
}

func TestInterruptedRead(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{nil, false},
		{context.Canceled, true},
		{context.DeadlineExceeded, true},
		{errors.New("invalid JSON"), false},
		{&APIError{Method: "GET", StatusCode: 400}, false},
		{&APIError{Method: "GET", StatusCode: 401}, false},
		{&APIError{Method: "GET", StatusCode: 403}, false},
		{&APIError{Method: "GET", StatusCode: 404}, false},
		{&APIError{Method: "GET", StatusCode: 408}, true},
		{&APIError{Method: "GET", StatusCode: 409}, false},
		{&APIError{Method: "GET", StatusCode: 422}, false},
		{&APIError{Method: "GET", StatusCode: 429}, true},
		{&APIError{Method: "GET", StatusCode: 500}, true},
		{&APIError{Method: "GET", StatusCode: 502}, true},
		{&APIError{Method: "GET", StatusCode: 503}, true},
		{&APIError{Method: "GET", StatusCode: 504}, true},
		{&APIError{Method: "POST", StatusCode: 503}, false},
		{&APIError{Method: "PUT", StatusCode: 429}, false},
		{&APIError{Method: "DELETE", StatusCode: 504}, false},
	} {
		if InterruptedRead(tc.err) != tc.want {
			t.Errorf("InterruptedRead(%v), expected %t", tc.err, tc.want)
		}
	}
}

func TestInterruptedTransportUsesRequestMethod(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "32")
		_, _ = io.WriteString(w, "partial")
	}))
	defer srv.Close()
	c := New(srv.URL, "mock")
	for _, method := range []string{"GET", "POST", "PUT", "DELETE"} {
		_, _, err := c.do(t.Context(), method, "/items", nil)
		if err == nil || InterruptedRead(err) != (method == "GET") || !RequestFailed(err, method) || RequestFailed(err, "PUT") != (method == "PUT") {
			t.Errorf("truncated %s response: %v", method, err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, _, err = c.do(ctx, method, "/items", nil)
		if !errors.Is(err, context.Canceled) || InterruptedRead(err) != (method == "GET") || !RequestFailed(err, method) || RequestFailed(err, "PUT") != (method == "PUT") {
			t.Errorf("cancelled %s: %v", method, err)
		}
	}
}

func TestWaitForTimeoutScopesRead(t *testing.T) {
	c := New("http://unused.invalid", "mock")
	calls := 0
	err := c.WaitForTimeout(t.Context(), 50*time.Millisecond, func(ctx context.Context) (bool, error) {
		calls++
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("missing deadline")
		}
		<-ctx.Done()
		return false, ctx.Err()
	})
	if !errors.Is(err, context.DeadlineExceeded) || calls != 1 {
		t.Errorf("expected one interrupted read, got %d calls and %v", calls, err)
	}
}
