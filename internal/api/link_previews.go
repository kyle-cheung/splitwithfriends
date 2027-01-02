package api

import (
	"bytes"
	"context"
	"errors"
	"html"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kyle-cheung/splitwithfriends/internal/linkpreview"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
	"golang.org/x/text/unicode/norm"
)

// Link previews: chat apps read the head tags of a shared /e/, /claim/ or /join/ link and fetch
// the image it names. The tags carry the bill title or group name and, for bills, the payer's
// first name. Never amounts, other people's names or the token in visible text. The image URL
// has to carry the token, so /og/ paths are redacted in logs and never cached by shared caches.
const (
	linkPreviewLookupTimeout   = 2 * time.Second
	linkPreviewRenderWait      = 5 * time.Second
	linkPreviewMaxRenders      = 2
	linkPreviewCacheBytes      = 8 << 20
	linkPreviewMaxTokenLen     = 128
	linkPreviewMaxTitleRunes   = 200
	linkPreviewImageRatePerSec = 30.0 / 60.0 // 30 images/min sustained per IP
	linkPreviewImageRateBurst  = 30
	linkPreviewPageRatePerSec  = 60.0 / 60.0 // 60 page lookups/min sustained per IP
	linkPreviewPageRateBurst   = 60

	linkPreviewGenericImagePath = "/og/link.png"
	linkPreviewBillImagePrefix  = "/og/e/"
	linkPreviewJoinImagePrefix  = "/og/join/"

	linkPreviewSiteName        = "Receipt Club"
	linkPreviewGenericTitle    = "Receipt Club"
	linkPreviewGenericDesc     = "The easiest way to split bills with friends."
	linkPreviewGenericAlt      = "The easiest way to split the bill, on Receipt Club"
	linkPreviewBillDesc        = "Tap what you had and see your share"
	linkPreviewInviteDesc      = "Split expenses together on Receipt Club"
	linkPreviewInviteTitlePref = "Join "
)

type linkPreviewStore interface {
	GetSharedBillLinkPreview(ctx context.Context, token string) (*store.SharedBillLinkPreview, error)
	GetInviteLinkPreviewGroupName(ctx context.Context, token string) (string, error)
}

// LinkPreviews builds per-link head tags for the SPA and serves the preview images.
type LinkPreviews struct {
	store             linkPreviewStore // nil: every link gets the generic card
	baseURL           string
	renderer          *linkpreview.Renderer
	imageLimiter      *ipRateLimiter
	pageLimiter       *ipRateLimiter // separate, so loading pages never uses up the image budget
	trustProxyHeaders string
}

// NewLinkPreviews returns link previews backed by st (which may be nil), with absolute URLs
// under baseURL.
func NewLinkPreviews(st *store.Store, baseURL, trustProxyHeaders string) *LinkPreviews {
	p := &LinkPreviews{
		baseURL:           baseURL,
		renderer:          linkpreview.NewRenderer(linkPreviewMaxRenders, linkPreviewCacheBytes),
		imageLimiter:      newIPRateLimiter(linkPreviewImageRatePerSec, linkPreviewImageRateBurst),
		pageLimiter:       newIPRateLimiter(linkPreviewPageRatePerSec, linkPreviewPageRateBurst),
		trustProxyHeaders: trustProxyHeaders,
	}
	if st != nil {
		p.store = st
	}
	return p
}

// RegisterRoutes adds the preview image routes. Patterns take a whole segment, so the ".png"
// suffix is checked in the handler.
func (p *LinkPreviews) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+linkPreviewGenericImagePath, p.serveGenericImage)
	mux.HandleFunc("GET "+linkPreviewBillImagePrefix+"{file}", p.serveLinkImage(linkpreview.SharedBill))
	mux.HandleFunc("GET "+linkPreviewJoinImagePrefix+"{file}", p.serveLinkImage(linkpreview.Invite))
}

var previewedLinkRoutes = []struct {
	prefix string
	kind   linkpreview.Kind
}{
	{"/e/", linkpreview.SharedBill},
	{"/claim/", linkpreview.SharedBill},
	{"/join/", linkpreview.Invite},
}

// linkFromPath maps an SPA path to the link it shares, matching the routes in web/src/App.svelte
// (case-sensitive, one token segment). /scan/ and anything else are not previewed.
func linkFromPath(cleanPath string) (linkpreview.Kind, string) {
	for _, route := range previewedLinkRoutes {
		if token, ok := strings.CutPrefix(cleanPath, route.prefix); ok && !strings.Contains(token, "/") {
			return route.kind, token
		}
	}
	return linkpreview.Generic, ""
}

// validLinkToken accepts the base64url tokens the store issues, so junk never reaches the DB.
func validLinkToken(token string) bool {
	if token == "" || len(token) > linkPreviewMaxTokenLen {
		return false
	}
	for i := 0; i < len(token); i++ {
		c := token[i]
		if !(c >= 'a' && c <= 'z') && !(c >= 'A' && c <= 'Z') && !(c >= '0' && c <= '9') && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

// lookup loads what a live link's preview shows. Any failure, including a dead token, returns
// false so the caller falls back to the generic card exactly as for an unknown token.
func (p *LinkPreviews) lookup(ctx context.Context, kind linkpreview.Kind, token string) (linkpreview.Card, bool) {
	if p.store == nil || kind == linkpreview.Generic || !validLinkToken(token) {
		return linkpreview.Card{}, false
	}
	ctx, cancel := context.WithTimeout(ctx, linkPreviewLookupTimeout)
	defer cancel()

	var card linkpreview.Card
	var err error
	switch kind {
	case linkpreview.SharedBill:
		var bill *store.SharedBillLinkPreview
		if bill, err = p.store.GetSharedBillLinkPreview(ctx, token); err == nil {
			card = linkpreview.Card{Kind: kind, Payer: firstName(bill.PayerName), Title: bill.Title}
		}
	case linkpreview.Invite:
		var name string
		if name, err = p.store.GetInviteLinkPreviewGroupName(ctx, token); err == nil {
			card = linkpreview.Card{Kind: kind, Title: name}
		}
	}
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			slog.Default().Warn("link preview lookup failed", "error", err)
		}
		return linkpreview.Card{}, false
	}
	card.Title = clipRunes(strings.TrimSpace(norm.NFC.String(card.Title)), linkPreviewMaxTitleRunes)
	if card.Title == "" {
		return linkpreview.Card{}, false
	}
	return card, true
}

// firstName is the only part of anyone's name a preview may show. Something that looks like an
// email address is not a name, so it is left out.
func firstName(displayName string) string {
	fields := strings.Fields(norm.NFC.String(displayName))
	if len(fields) == 0 || strings.Contains(fields[0], "@") {
		return ""
	}
	return clipRunes(fields[0], 40)
}

func clipRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// headTags returns the escaped <title>, description, Open Graph and Twitter tags for a link page.
func (p *LinkPreviews) headTags(r *http.Request, cleanPath string) []byte {
	origin := publicOrigin(p.baseURL, r)
	kind, token := linkFromPath(cleanPath)
	var card linkpreview.Card
	ok := false
	// Only real lookups spend the page budget. Once it runs out the page still loads, with the
	// generic card: a preview is never worth an error page.
	if kind != linkpreview.Generic && validLinkToken(token) {
		if allowed, _ := p.pageLimiter.allow(clientIPWithMode(r, p.trustProxyHeaders)); allowed {
			card, ok = p.lookup(r.Context(), kind, token)
		}
	}

	// pageURL (og:url) is set only for live links: the generic card must stay identical for dead
	// and unknown tokens, so it never names the requested URL.
	title, desc, alt, image, pageURL := linkPreviewGenericTitle, linkPreviewGenericDesc, linkPreviewGenericAlt, origin+linkPreviewGenericImagePath, ""
	if ok {
		// The alt text says what the image draws, so a payer name the font cannot draw is left
		// out of both.
		alt = card.Eyebrow() + " " + card.Title
		switch card.Kind {
		case linkpreview.SharedBill:
			title, desc = card.Title, linkPreviewBillDesc
			image = origin + linkPreviewBillImagePrefix + token + ".png"
			pageURL = origin + "/e/" + token // the canonical share URL, also for /claim/ links
		case linkpreview.Invite:
			title, desc = linkPreviewInviteTitlePref+card.Title, linkPreviewInviteDesc
			image = origin + linkPreviewJoinImagePrefix + token + ".png"
			pageURL = origin + "/join/" + token
		}
	}

	var b bytes.Buffer
	b.WriteString("<title>" + html.EscapeString(title) + "</title>\n")
	meta := func(attr, key, value string) {
		b.WriteString(`<meta ` + attr + `="` + key + `" content="` + html.EscapeString(value) + `" />` + "\n")
	}
	meta("name", "description", desc)
	meta("property", "og:type", "website")
	meta("property", "og:site_name", linkPreviewSiteName)
	if pageURL != "" {
		meta("property", "og:url", pageURL)
	}
	meta("property", "og:title", title)
	meta("property", "og:description", desc)
	meta("property", "og:image", image)
	meta("property", "og:image:type", "image/png")
	meta("property", "og:image:width", strconv.Itoa(linkpreview.Width))
	meta("property", "og:image:height", strconv.Itoa(linkpreview.Height))
	meta("property", "og:image:alt", alt)
	meta("name", "twitter:card", "summary_large_image")
	return b.Bytes()
}

func (p *LinkPreviews) serveGenericImage(w http.ResponseWriter, r *http.Request) {
	png, err := p.renderer.Generic()
	if err != nil {
		slog.Default().Error("render generic link preview", "error", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	writePreviewPNG(w, r, png, "public, max-age=86400")
}

// serveLinkImage serves a token's preview. Dead and unknown tokens get the generic image with
// the same status and headers as a live one, so the response does not say which it was.
func (p *LinkPreviews) serveLinkImage(kind linkpreview.Kind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if allowed, retryAfter := p.imageLimiter.allow(clientIPWithMode(r, p.trustProxyHeaders)); !allowed {
			writeRateLimited(w, retryAfter)
			return
		}
		token, ok := strings.CutSuffix(r.PathValue("file"), ".png")
		if !ok {
			http.NotFound(w, r)
			return
		}
		card, _ := p.lookup(r.Context(), kind, token)

		ctx, cancel := context.WithTimeout(r.Context(), linkPreviewRenderWait)
		defer cancel()
		png, err := p.renderer.PNG(ctx, card)
		if errors.Is(err, linkpreview.ErrBusy) {
			w.Header().Set("Retry-After", "5")
			http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
			return
		}
		if err != nil {
			slog.Default().Error("render link preview", "error", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		// The token is a bearer secret and a reset must retire it, so nothing may keep a copy.
		writePreviewPNG(w, r, png, "private, no-store")
	}
}

func writePreviewPNG(w http.ResponseWriter, r *http.Request, png []byte, cacheControl string) {
	h := w.Header()
	h.Set("Content-Type", "image/png")
	h.Set("Cache-Control", cacheControl)
	h.Set("X-Robots-Tag", "noindex, nofollow")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(png))
}

// publicOrigin is the scheme and host for absolute links: BASE_URL when set, otherwise the
// request host, exactly like buildSharedExpenseURL, buildInviteURL and buildHandoffURL.
func publicOrigin(baseURL string, r *http.Request) string {
	if base := strings.TrimRight(strings.TrimSpace(baseURL), "/"); base != "" {
		return base
	}
	if r != nil && strings.TrimSpace(r.Host) != "" {
		scheme := "http"
		if r.TLS != nil || strings.EqualFold(firstForwardedProto(r.Header.Get("X-Forwarded-Proto")), "https") {
			scheme = "https"
		}
		return scheme + "://" + strings.TrimSpace(r.Host)
	}
	return ""
}
