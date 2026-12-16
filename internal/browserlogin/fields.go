package browserlogin

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"maunium.net/go/mautrix/bridgev2"
)

type cookie struct{ Name, Value, Domain string }

type request struct {
	URL         string
	Headers     map[string]string // lower-case names
	Body        string
	ContentType string
}

// observed is everything the browser session has seen so far.
type observed struct {
	Cookies   []cookie
	Local     map[string]string // localStorage of the current page
	Requests  []request
	Extracted map[string]string // ExtractJS result, keyed by field ID
	URLs      []string          // URLs of open tabs
}

// resolve maps every field it can find to a value. missing lists required
// fields that are still unknown.
func resolve(fields []bridgev2.LoginCookieField, obs *observed) (values map[string]string, missing []string) {
	values = map[string]string{}
	for _, f := range fields {
		var pattern *regexp.Regexp
		badPattern := false
		if f.Pattern != "" {
			var err error
			pattern, err = regexp.Compile(f.Pattern)
			badPattern = err != nil
		}
		// A pattern we cannot compile accepts nothing, rather than everything.
		ok := func(v string) bool { return v != "" && !badPattern && (pattern == nil || pattern.MatchString(v)) }
		if v := obs.Extracted[f.ID]; ok(v) {
			values[f.ID] = v
			continue
		}
		for _, src := range f.Sources {
			if v := lookup(src, obs, ok); v != "" {
				values[f.ID] = v
				break
			}
		}
		if values[f.ID] == "" && f.Required {
			missing = append(missing, f.ID)
		}
	}
	return values, missing
}

func lookup(src bridgev2.LoginCookieFieldSource, obs *observed, ok func(string) bool) string {
	var reqRe *regexp.Regexp
	if src.RequestURLRegex != "" {
		var err error
		if reqRe, err = regexp.Compile(src.RequestURLRegex); err != nil {
			// Never fall back to "any request": that could capture a token
			// sent to an unrelated URL.
			return ""
		}
	}
	matchURL := func(u string) bool { return reqRe == nil || reqRe.MatchString(u) }
	switch src.Type {
	case bridgev2.LoginCookieTypeCookie:
		// The cookie on the exact domain first: a site can set one with the
		// same name on a subdomain (e.g. a workspace's own host). Within each
		// pass, every raw value is tried before any decoded one, so an older
		// encoded cookie cannot win over a valid raw one.
		//
		// Some sites store cookies URL-encoded (Slack's "d" holds %2F and %2B),
		// while the connector's pattern and login expect the decoded value.
		// Decode only when no raw value passes: other connectors, such as
		// Meta's for its "xs" cookie, want the value exactly as sent.
		// PathUnescape keeps a literal "+" (QueryUnescape would make it a space).
		for _, exact := range []bool{true, false} {
			var cands []string
			for _, c := range obs.Cookies {
				if c.Name == src.Name && domainMatches(c.Domain, src.CookieDomain) &&
					exact == (src.CookieDomain == "" || sameDomain(c.Domain, src.CookieDomain)) {
					cands = append(cands, c.Value)
				}
			}
			for _, v := range cands {
				if ok(v) {
					return v
				}
			}
			for _, v := range cands {
				if dec, err := url.PathUnescape(v); err == nil && dec != v && ok(dec) {
					return dec
				}
			}
		}
	case bridgev2.LoginCookieTypeLocalStorage:
		if v := obs.Local[src.Name]; ok(v) {
			return v
		}
	case bridgev2.LoginCookieTypeRequestHeader:
		// Newest request first: tokens can rotate during sign-in.
		for i := len(obs.Requests) - 1; i >= 0; i-- {
			r := obs.Requests[i]
			if matchURL(r.URL) {
				if v := r.Headers[strings.ToLower(src.Name)]; ok(v) {
					return v
				}
			}
		}
	case bridgev2.LoginCookieTypeRequestBody:
		for i := len(obs.Requests) - 1; i >= 0; i-- {
			r := obs.Requests[i]
			if r.Body != "" && matchURL(r.URL) {
				if v := bodyField(r.Body, r.ContentType, src.Name); ok(v) {
					return v
				}
			}
		}
	case bridgev2.LoginCookieTypeRedirectURL:
		for i := len(obs.Requests) - 1; i >= 0; i-- {
			if u := obs.Requests[i].URL; reqRe != nil && reqRe.MatchString(u) && ok(u) {
				return u
			}
		}
	case bridgev2.LoginCookieTypeSpecial:
		if v := obs.Extracted[src.Name]; ok(v) {
			return v
		}
	}
	return ""
}

// sameDomain reports whether two cookie domains are the same, ignoring case
// and a leading dot.
func sameDomain(a, b string) bool {
	return strings.TrimPrefix(strings.ToLower(a), ".") == strings.TrimPrefix(strings.ToLower(b), ".")
}

func domainMatches(have, want string) bool {
	have = strings.TrimPrefix(strings.ToLower(have), ".")
	want = strings.TrimPrefix(strings.ToLower(want), ".")
	return want == "" || have == want || strings.HasSuffix(have, "."+want)
}

// bodyField reads one top-level field from a JSON, multipart or urlencoded body.
func bodyField(body, contentType, name string) string {
	trimmed := strings.TrimSpace(body)
	if strings.HasPrefix(trimmed, "{") {
		// UseNumber keeps numeric IDs above 2^53 exact.
		dec := json.NewDecoder(strings.NewReader(trimmed))
		dec.UseNumber()
		var m map[string]any
		// The body must be exactly one object: nothing may follow it.
		if dec.Decode(&m) == nil && dec.Decode(new(json.RawMessage)) == io.EOF {
			return scalar(m[name])
		}
	}
	if kind, params, err := mime.ParseMediaType(contentType); err == nil && strings.HasPrefix(kind, "multipart/") && params["boundary"] != "" {
		mr := multipart.NewReader(bytes.NewReader([]byte(body)), params["boundary"])
		if form, err := mr.ReadForm(1 << 20); err == nil {
			if v := form.Value[name]; len(v) > 0 {
				return v[0]
			}
		}
		return ""
	}
	if q, err := url.ParseQuery(trimmed); err == nil {
		return q.Get(name)
	}
	return ""
}

func scalar(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case json.Number:
		return x.String()
	case float64:
		// 'f' keeps large numeric IDs exact; %v would print 1.23456789e+08.
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}

// Cookie is a cookie a browser holds, for ResolveCookies.
type Cookie = cookie

// ResolveCookies maps a cookies step's fields to values from a browser's
// cookies alone, the way a sign-in window does. missing lists the required
// fields still unknown.
func ResolveCookies(fields []bridgev2.LoginCookieField, cookies []Cookie) (values map[string]string, missing []string) {
	return resolve(fields, &observed{Cookies: cookies})
}

// URLMatches reports whether u matches a cookies step's WaitForURLPattern
// (an empty pattern matches every address).
func URLMatches(pattern, u string) bool { return urlMatches(pattern, []string{u}) }

// urlMatches reports whether any open tab matches the step's wait pattern.
func urlMatches(pattern string, urls []string) bool {
	if pattern == "" {
		return true
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return false
	}
	for _, u := range urls {
		if re.MatchString(u) {
			return true
		}
	}
	return false
}
