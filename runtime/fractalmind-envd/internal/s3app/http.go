package s3app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const authority = "127.0.0.1:8333"

type request struct {
	Method, URI, Date, Hash, Auth, Condition string
	Body                                     []byte
}
type result struct {
	Status int
	Body   []byte
	Length int64
	ETag   string
}

var authorization = regexp.MustCompile(`^AWS4-HMAC-SHA256 Credential=[A-Za-z0-9_-]{1,128}/([0-9]{8})/us-east-1/s3/aws4_request, SignedHeaders=([a-z0-9;-]+), Signature=[0-9a-f]{64}$`)
var dateFormat = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z$`)

// Both peers validate the same typed operation. No URL, raw HTTP request,
// additional header, or user-chosen destination can reach the transport.
func (q request) allowed(c Config) bool {
	if len(q.Body) > MaxObject || len(q.URI) > 1024 || len(q.Auth) > 512 || !dateFormat.MatchString(q.Date) {
		return false
	}
	match := authorization.FindStringSubmatch(q.Auth)
	sum := sha256.Sum256(q.Body)
	if match == nil || match[1] != q.Date[:8] || q.Hash != hex.EncodeToString(sum[:]) {
		return false
	}
	signed := "host;x-amz-content-sha256;x-amz-date"
	switch q.Method {
	case "PUT":
		if q.Condition != "*" {
			return false
		}
		signed = "host;if-none-match;x-amz-content-sha256;x-amz-date"
	case "GET", "HEAD":
		if len(q.Body) != 0 || q.Condition != "" {
			return false
		}
	default:
		return false
	}
	if match[2] != signed && !(q.Method == "PUT" && match[2] == "content-length;"+signed) {
		return false
	}
	root := "/" + c.Bucket + "/"
	if !strings.HasPrefix(q.URI, root) {
		return false
	}
	key, query, list := strings.Cut(strings.TrimPrefix(q.URI, root), "?")
	if !list {
		return strings.HasPrefix(key, c.Prefix) && validKey(key)
	}
	if q.Method != "GET" || key != "" {
		return false
	}
	values, err := url.ParseQuery(query)
	if err != nil || len(values) != 3 || values.Encode() != query || values.Get("list-type") != "2" {
		return false
	}
	for _, vs := range values {
		if len(vs) != 1 {
			return false
		}
	}
	n, err := strconv.Atoi(values.Get("max-keys"))
	prefix := values.Get("prefix")
	return err == nil && n > 0 && n <= 100 && strconv.Itoa(n) == values.Get("max-keys") && strings.HasPrefix(prefix, c.Prefix) && validKey(strings.TrimSuffix(prefix, "/"))
}

func parse(r *http.Request, c Config) (request, bool) {
	if r.Host != authority || r.URL.IsAbs() || r.ContentLength < 0 || r.ContentLength > MaxObject || len(r.TransferEncoding) != 0 || len(r.Trailer) != 0 {
		return request{}, false
	}
	for name, values := range r.Header {
		if len(values) != 1 {
			return request{}, false
		}
		switch name {
		case "Authorization", "X-Amz-Date", "X-Amz-Content-Sha256", "If-None-Match", "Content-Length", "User-Agent", "Accept", "Connection", "Expect":
		default:
			return request{}, false
		}
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, MaxObject+1))
	if err != nil || int64(len(b)) != r.ContentLength {
		return request{}, false
	}
	q := request{Method: r.Method, URI: r.RequestURI, Date: r.Header.Get("X-Amz-Date"), Hash: r.Header.Get("X-Amz-Content-Sha256"), Auth: r.Header.Get("Authorization"), Condition: r.Header.Get("If-None-Match"), Body: b}
	return q, q.allowed(c)
}

// A fresh connection per operation prevents HTTP transport retries. RoundTrip
// never follows a redirect. A lost PUT response requires an independent read.
func execute(ctx context.Context, c Config, q request, transport http.RoundTripper) result {
	fail := result{Status: 502}
	if !q.allowed(c) {
		return result{Status: 403}
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, q.Method, "http://"+authority+q.URI, bytes.NewReader(q.Body))
	if err != nil {
		return fail
	}
	r.Header.Set("Authorization", q.Auth)
	r.Header.Set("X-Amz-Date", q.Date)
	r.Header.Set("X-Amz-Content-Sha256", q.Hash)
	if q.Method == "PUT" {
		r.Header.Set("If-None-Match", "*")
	}
	res, err := transport.RoundTrip(r)
	if err != nil {
		return fail
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case 200:
	case 400, 403, 404, 409, 412, 413, 429, 503:
		return result{Status: res.StatusCode}
	default:
		return fail
	}
	if res.ContentLength > MaxObject {
		return fail
	}
	out := result{Status: 200, Length: res.ContentLength, ETag: res.Header.Get("ETag")}
	if q.Method == "HEAD" {
		if out.Length < 0 {
			return fail
		}
		return out
	}
	out.Body, err = io.ReadAll(io.LimitReader(res.Body, MaxObject+1))
	if err != nil || len(out.Body) > MaxObject || out.Length >= 0 && out.Length != int64(len(out.Body)) {
		return fail
	}
	out.Length = int64(len(out.Body))
	return out
}

// Release the single-flight slot before writing any response bytes. A client
// can finish reading a large body and send its next request before Write returns.
func (a *App) handle(r *http.Request) result {
	if !a.busy.CompareAndSwap(false, true) {
		return result{Status: 503}
	}
	defer a.busy.Store(false)
	q, ok := parse(r, a.cfg)
	if !ok {
		return result{Status: 403}
	}
	ctx, cancel := context.WithTimeout(r.Context(), exchangeTimeout)
	defer cancel()
	res, ok := a.exchange(ctx, q)
	if !ok || res.Status < 200 || res.Status > 599 || res.Status/100 == 3 || res.Length < 0 || res.Length > MaxObject || len(res.Body) > MaxObject || (q.Method != "HEAD" && int64(len(res.Body)) != res.Length) {
		return result{Status: 502}
	}
	return res
}

func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Connection", "close")
	res := a.handle(r)
	if res.ETag != "" && len(res.ETag) <= 256 && !strings.ContainsAny(res.ETag, "\r\n") {
		w.Header().Set("ETag", res.ETag)
	}
	w.Header().Set("Content-Length", strconv.FormatInt(res.Length, 10))
	w.WriteHeader(res.Status)
	if r.Method != "HEAD" {
		_, _ = w.Write(res.Body)
	}
}
