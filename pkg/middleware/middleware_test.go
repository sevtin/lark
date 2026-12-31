package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"lark/pkg/xhttp"
)

func responseCode(t *testing.T, response *httptest.ResponseRecorder) int32 {
	t.Helper()
	var result xhttp.Result
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err, response.Body.String())
	}
	return result.Code
}

func TestWsAuthRejectsEmptyToken(t *testing.T) {
	for _, path := range []string{"/ws", "/ws?token=", "/ws?token=%20%20"} {
		router := gin.New()
		router.GET("/ws", WsAuth(nil), func(c *gin.Context) { t.Error("empty token reached handler") })
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if code := responseCode(t, response); code != xhttp.ERROR_CODE_HTTP_TOKEN_ERR {
			t.Fatal(code)
		}
	}
}

func TestIPRateLimiterConcurrentRequests(t *testing.T) {
	limiter := NewIPRateLimiter(1, 3)
	t.Cleanup(limiter.Close)
	var allowed atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 100 {
		wg.Go(func() {
			<-start
			if limiter.AddIP("shared").Allow() {
				allowed.Add(1)
			}
		})
	}
	close(start)
	wg.Wait()
	if got := allowed.Load(); got != 3 {
		t.Fatalf("allowed=%d, want 3", got)
	}
	if !limiter.AddIP("other").Allow() {
		t.Error("different IP shares bucket")
	}
}

func TestIPRateLimiterTTLAndClose(t *testing.T) {
	limiter := NewIPRateLimiter(60000, 1, time.Hour)
	t.Cleanup(limiter.Close)
	first := limiter.AddIP("ip")
	if ttl, ok := limiter.ips.GetTTL("ip"); !ok || ttl <= 0 || ttl > time.Hour {
		t.Fatalf("ttl=%s found=%v", ttl, ok)
	}
	limiter.ips.SetWithTTL("ip", first, 1, time.Minute)
	limiter.ips.Wait()
	if limiter.AddIP("ip") != first {
		t.Fatal("bucket replaced before expiry")
	}
	if ttl, _ := limiter.ips.GetTTL("ip"); ttl < 59*time.Minute {
		t.Fatalf("TTL was not refreshed: %s", ttl)
	}
	limiter.ips.SetWithTTL("ip", first, 1, time.Nanosecond)
	limiter.ips.Wait()
	time.Sleep(time.Millisecond)
	if limiter.AddIP("ip") == first {
		t.Fatal("expired bucket retained")
	}
	limiter.Close()
	limiter.Close()
	if limiter.AddIP("ip").Allow() {
		t.Fatal("closed limiter allowed request")
	}
	slow := NewIPRateLimiter(1, 20, time.Second)
	t.Cleanup(slow.Close)
	if slow.ttl < 20*time.Minute {
		t.Fatal("TTL shorter than refill")
	}
}

func TestIPRateLimiterInvalidConfig(t *testing.T) {
	for _, args := range [][2]int{{0, 1}, {-1, 1}, {1, 0}, {1, -1}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Error("invalid config accepted", args)
				}
			}()
			NewIPRateLimiter(args[0], args[1])
		}()
	}
}

func TestIpLimiterHTTP(t *testing.T) {
	limiter := NewIPRateLimiter(1, 1)
	t.Cleanup(limiter.Close)
	router := gin.New()
	router.GET("/", limiter.IpLimiter(), func(c *gin.Context) { c.Status(http.StatusNoContent) })
	for _, want := range []int{http.StatusNoContent, http.StatusTooManyRequests} {
		response := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		request.RemoteAddr = "192.0.2.1:1234"
		router.ServeHTTP(response, request)
		if response.Code != want {
			t.Fatalf("status=%d want=%d", response.Code, want)
		}
	}
}

func TestCors(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		origins                   []string
		origin, method, preflight string
		status                    int
		allow, credentials        string
	}{
		{"default", nil, "https://example.com", "GET", "", 204, "*", ""},
		{"trusted", []string{"https://example.com"}, "https://example.com", "GET", "", 204, "https://example.com", "true"},
		{"denied", []string{"https://example.com"}, "https://evil.test", "GET", "", 403, "", ""},
		{"wildcard", []string{"*"}, "https://example.com", "GET", "", 204, "*", ""},
		{"preflight", []string{"https://example.com"}, "https://example.com", "OPTIONS", "POST", 204, "https://example.com", "true"},
		{"ordinary options", nil, "", "OPTIONS", "", 202, "", ""},
		{"noncors", []string{"https://example.com"}, "", "GET", "", 204, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router := gin.New()
			router.Use(func(c *gin.Context) { c.Header("Vary", "Accept-Encoding") }, Cors(tc.origins...))
			router.GET("/", func(c *gin.Context) { c.Status(204) })
			router.OPTIONS("/", func(c *gin.Context) { c.Status(202) })
			request := httptest.NewRequest(tc.method, "/", nil)
			request.Header.Set("Origin", tc.origin)
			request.Header.Set("Access-Control-Request-Method", tc.preflight)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != tc.status || response.Header().Get("Access-Control-Allow-Origin") != tc.allow || response.Header().Get("Access-Control-Allow-Credentials") != tc.credentials {
				t.Fatal(response.Code, response.Header())
			}
			vary := response.Header().Values("Vary")
			if len(vary) == 0 || vary[0] != "Accept-Encoding" {
				t.Fatal("Vary overwritten", vary)
			}
			if !slices.Contains(vary, "Origin") {
				t.Fatal("missing Vary Origin", vary)
			}
			if tc.method == http.MethodOptions && !slices.Contains(vary, "Access-Control-Request-Method") {
				t.Fatal("missing Vary Access-Control-Request-Method", vary)
			}
		})
	}
}

func TestStatisticsUnmatchedRoute(t *testing.T) {
	router := gin.New()
	router.Use(Statistics(nil))
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/missing", nil))
	if response.Code != http.StatusNotFound {
		t.Fatal(response.Code)
	}
}

// Ensure the middleware accepts cookies produced by the application's signer.
func TestIPRateLimiterConcurrentClose(t *testing.T) {
	limiter := NewIPRateLimiter(60, 10)
	t.Cleanup(limiter.Close)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			for range 50 {
				limiter.AddIP("shared").Allow()
			}
		})
	}
	for range 3 {
		wg.Go(limiter.Close)
	}
	wg.Wait()
	if limiter.AddIP("shared").Allow() {
		t.Fatal("closed limiter allowed request")
	}
}

func TestCorsSameOrigin(t *testing.T) {
	for _, scheme := range []string{"http", "https"} {
		t.Run(scheme, func(t *testing.T) {
			router := gin.New()
			router.Use(Cors("https://trusted.example"))
			router.POST("/", func(c *gin.Context) { c.Status(http.StatusNoContent) })
			origin := scheme + "://app.example:8080"
			request := httptest.NewRequest(http.MethodPost, origin+"/", nil)
			request.Header.Set("Origin", origin)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != http.StatusNoContent {
				t.Fatalf("same-origin request rejected: %d", response.Code)
			}
			if response.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Fatal("same-origin request received CORS permission")
			}
			// A differing scheme is cross-origin even when the host matches.
			other := "https://app.example:8080"
			if scheme == "https" {
				other = "http://app.example:8080"
			}
			request = httptest.NewRequest(http.MethodPost, origin+"/", nil)
			request.Header.Set("Origin", other)
			response = httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != http.StatusForbidden {
				t.Fatalf("cross-origin request accepted: %d", response.Code)
			}
		})
	}
}

func TestIPRateLimiterConcurrentIPs(t *testing.T) {
	limiter := NewIPRateLimiter(1, 1)
	t.Cleanup(limiter.Close)
	var wg sync.WaitGroup
	for i := range 128 {
		wg.Go(func() {
			ip := strconv.Itoa(i)
			first := limiter.AddIP(ip)
			if !first.Allow() {
				t.Errorf("initial request for IP %s was rejected", ip)
			}
			for range 10 {
				if got := limiter.AddIP(ip); got != first || got.Allow() {
					t.Errorf("IP %s bucket changed or allowed an excess request", ip)
					return
				}
			}
		})
	}
	wg.Wait()
}
