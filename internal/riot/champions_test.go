package riot

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func championServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("local HTTP listeners are unavailable: %v", err)
	}
	server := httptest.NewUnstartedServer(handler)
	server.Listener = listener
	server.Start()
	t.Cleanup(server.Close)
	return server
}

func writeChampionData(w http.ResponseWriter, path string) bool {
	switch path {
	case "/api/versions.json":
		_, _ = w.Write([]byte(`["14.15.1"]`))
	case "/cdn/14.15.1/data/en_US/champion.json":
		_, _ = w.Write([]byte(`{"data":{"MonkeyKing":{"key":"62","name":"Wukong","tags":["Fighter","Tank"]}}}`))
	default:
		return false
	}
	return true
}

func TestIconURLBuildsTheDataDragonCDNPath(t *testing.T) {
	server := championServer(t, func(w http.ResponseWriter, r *http.Request) {
		if !writeChampionData(w, r.URL.Path) {
			http.NotFound(w, r)
		}
	})
	c := NewChampions(time.Second, nil)
	c.BaseURL = server.URL
	if got, want := c.IconURL(context.Background(), 62), server.URL+"/cdn/14.15.1/img/champion/MonkeyKing.png"; got != want {
		t.Fatalf("IconURL = %q, want %q", got, want)
	}
	if got := c.DisplayName(context.Background(), 62); got != "Wukong" {
		t.Fatalf("DisplayName = %q", got)
	}
	if got := c.Slug(context.Background(), 62); got != "MonkeyKing" {
		t.Fatalf("Slug = %q", got)
	}
	if got := c.Tags(context.Background(), 62); len(got) != 2 || got[0] != "Fighter" || got[1] != "Tank" {
		t.Fatalf("Tags = %q", got)
	}
}

func TestPositionRatesComeFromTheRatesURL(t *testing.T) {
	server := championServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/rates.json" {
			_, _ = w.Write([]byte(`{"data":{"62":{"TOP":{"playRate":3.5},"JUNGLE":{"playRate":1.5},"MIDDLE":{"playRate":0},"BOTTOM":{"playRate":0},"UTILITY":{"playRate":0}}}}`))
			return
		}
		if !writeChampionData(w, r.URL.Path) {
			http.NotFound(w, r)
		}
	})
	c := NewChampions(time.Second, nil)
	c.BaseURL = server.URL
	c.RatesURL = server.URL + "/rates.json"
	if rates, ok := c.PositionRates(context.Background(), 62); !ok || rates != [5]float64{3.5, 1.5, 0, 0, 0} {
		t.Fatalf("rates = %v, %v", rates, ok)
	}
}

func TestChampionNamesSurviveAPlayRateOutage(t *testing.T) {
	server := championServer(t, func(w http.ResponseWriter, r *http.Request) {
		if !writeChampionData(w, r.URL.Path) {
			http.NotFound(w, r)
		}
	})
	c := NewChampions(time.Second, nil)
	c.BaseURL = server.URL
	c.RatesURL = server.URL + "/rates.json"
	if got := c.DisplayName(context.Background(), 62); got != "Wukong" {
		t.Fatalf("DisplayName = %q", got)
	}
	if _, ok := c.PositionRates(context.Background(), 62); ok {
		t.Fatal("rates reported without a rates source")
	}
}

func TestIconBytesDownloadsThePNG(t *testing.T) {
	png := []byte("not really a png")
	server := championServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cdn/14.15.1/img/champion/MonkeyKing.png" {
			_, _ = w.Write(png)
			return
		}
		if !writeChampionData(w, r.URL.Path) {
			http.NotFound(w, r)
		}
	})
	c := NewChampions(time.Second, nil)
	c.BaseURL = server.URL
	got, err := c.IconBytes(context.Background(), 62)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(png) {
		t.Fatalf("IconBytes = %q, want %q", got, png)
	}
}

func TestUnknownChampionIDFallsBackToAPlaceholderName(t *testing.T) {
	server := championServer(t, func(w http.ResponseWriter, r *http.Request) {
		if !writeChampionData(w, r.URL.Path) {
			http.NotFound(w, r)
		}
	})
	c := NewChampions(time.Second, nil)
	c.BaseURL = server.URL
	if got := c.DisplayName(context.Background(), 999); got != "Champion #999" {
		t.Fatalf("DisplayName = %q", got)
	}
	if got := c.IconURL(context.Background(), 999); got != "" {
		t.Fatalf("IconURL = %q", got)
	}
	if got := c.Slug(context.Background(), 999); got != "" {
		t.Fatalf("Slug = %q", got)
	}
	if _, err := c.IconBytes(context.Background(), 999); err == nil {
		t.Fatal("IconBytes unexpectedly succeeded")
	}
}

func TestZeroChampionIDReturnsEmpty(t *testing.T) {
	requests := 0
	server := championServer(t, func(w http.ResponseWriter, r *http.Request) { requests++; http.NotFound(w, r) })
	c := NewChampions(time.Second, nil)
	c.BaseURL = server.URL
	if c.DisplayName(context.Background(), 0) != "" || c.IconURL(context.Background(), 0) != "" || c.Slug(context.Background(), 0) != "" {
		t.Fatal("zero ID was not empty")
	}
	if requests != 0 {
		t.Fatalf("requests = %d, want 0", requests)
	}
}

func TestAFailedFetchIsNotRetriedWithinTheBackoffWindow(t *testing.T) {
	requests := 0
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	server := championServer(t, func(w http.ResponseWriter, r *http.Request) {
		requests++
		http.Error(w, "no", http.StatusInternalServerError)
	})
	c := NewChampions(time.Second, nil)
	c.BaseURL = server.URL
	c.Clock = func() time.Time { return now }
	_ = c.DisplayName(context.Background(), 62)
	_ = c.DisplayName(context.Background(), 62)
	if requests != 1 {
		t.Fatalf("requests = %d, want 1", requests)
	}
	now = now.Add(5*time.Minute + time.Second)
	_ = c.DisplayName(context.Background(), 62)
	if requests != 2 {
		t.Fatalf("requests = %d, want 2", requests)
	}
}
