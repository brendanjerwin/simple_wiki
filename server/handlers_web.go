package server

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/brendanjerwin/simple_wiki/static"
	"github.com/brendanjerwin/simple_wiki/tailscale"
	"github.com/brendanjerwin/simple_wiki/wikipage"
	"github.com/gin-contrib/multitemplate"
	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"
	"github.com/jcelliott/lumber"
)

const (
	// HTTP status codes
	httpStatusFound = 302
	httpStatusOK    = 200

	// Magic numbers
	maxSecretAttempts = 8
	maxContentLength  = 3

	// String constants
	rootPath                  = "/"
	uploadFailureMessage      = "Failed to upload: %s"
	uploadsPage               = "uploads"
	mimeTextPlain             = "text/plain"
	contentDispositionHeader  = "Content-Disposition"
	cacheControlHeader        = "Cache-Control"
	headerCacheControlNoStore = "no-store"
	bareTemplateName          = "bare.tmpl"
	indexTemplateName         = "index.tmpl"
)

var (
	hotTemplateReloading bool
	LogLevel             int = lumber.WARN
)

// GinRouter returns a new Gin router configured for the site.
// Optional middleware handlers are added before routes are registered.
func (s *Site) GinRouter(middleware ...gin.HandlerFunc) *gin.Engine {
	if s.Logger == nil {
		s.Logger = lumber.NewConsoleLogger(lumber.TRACE)
	}

	if hotTemplateReloading {
		gin.SetMode(gin.DebugMode)
	} else {
		gin.SetMode(gin.ReleaseMode)
	}

	router := gin.Default()
	router.SetFuncMap(template.FuncMap{
		"sniffContentType": s.sniffContentType,
	})

	if hotTemplateReloading {
		router.LoadHTMLGlob("server/templates/*.tmpl")
	} else {
		router.HTMLRender = s.loadTemplate()
	}

	// Add provided middleware before routes (important for observability)
	for _, mw := range middleware {
		router.Use(mw)
	}

	router.Use(sessions.Sessions("_session", s.SessionStore))

	// The CalDAV gateway runs before route matching so CalDAV-shaped
	// requests bypass Gin's wildcard GET handler and reach the
	// dedicated CalDAV server. Non-CalDAV traffic falls through to the
	// regular routes registered below. nil caldavServer makes the
	// gateway a no-op so test sites that don't wire CalDAV continue to
	// work unchanged.
	router.Use(s.caldavGateway())

	s.registerRoutes(router)
	return router
}

// caldavGateway returns a Gin middleware that intercepts CalDAV-shaped
// HTTP traffic and forwards it to the configured caldavServer. Regular
// page GETs, edits, and API calls fall through via c.Next().
//
// The gateway is registered before route matching so CalDAV verbs that
// Gin's wildcard /:page/*command handler would otherwise swallow (e.g.
// PROPFIND, REPORT) reach the dedicated CalDAV server instead. A nil
// caldavServer makes the gateway a pass-through — used in tests that
// don't need the CalDAV surface and in environments where CalDAV has
// not yet been wired by bootstrap.
func (s *Site) caldavGateway() gin.HandlerFunc {
	return func(c *gin.Context) {
		if s.caldavServer == nil || !shouldRouteToCalDAV(c.Request) {
			c.Next()
			return
		}
		// Authorize against the page named in the URL before forwarding to
		// the CalDAV server. CalDAV resource paths always begin with the
		// page identifier (e.g. /<page>/<list>/<uid>.ics for items, or
		// /<page>/ for collection lists), so taking the first segment is
		// sufficient. OPTIONS at the root has no page to gate — let it
		// through; the CalDAV server's own requireIdentity stops anonymous
		// callers from learning anything past the capability advertisement.
		if pageID := caldavRequestPageID(c.Request); pageID != "" {
			if !s.caldavCallerAuthorized(c.Request, pageID) {
				c.AbortWithStatus(http.StatusForbidden)
				return
			}
		}
		s.caldavServer.ServeHTTP(c.Writer, c.Request)
		c.Abort()
	}
}

// caldavRequestPageID extracts the wiki page identifier from a CalDAV
// request URL. Returns "" when the path has no page segment (e.g. the
// root OPTIONS probe), which the gateway treats as "no authorization
// needed at this layer."
func caldavRequestPageID(r *http.Request) wikipage.PageIdentifier {
	trimmed := strings.Trim(r.URL.Path, rootPath)
	if trimmed == "" {
		return ""
	}
	first := strings.SplitN(trimmed, rootPath, 2)[0]
	return wikipage.PageIdentifier(first)
}

// caldavCallerAuthorized returns whether the request's caller is allowed
// to access the named page under the wiki.authorization rules.
//
// Pages that don't exist are treated as authorized — the underlying
// CalDAV layer will produce its own 404. We don't synthesize a 404 here
// because that would leak existence information that the regular wiki
// layer also doesn't try to hide.
func (s *Site) caldavCallerAuthorized(r *http.Request, pageID wikipage.PageIdentifier) bool {
	_, fm, err := s.ReadFrontMatter(pageID)
	if err != nil {
		// Page absent → nothing to authorize against; let the CalDAV
		// layer handle it (it'll respond with the appropriate 404 / 405).
		// Other read errors fail closed so a transient disk issue cannot
		// silently expose a restricted page.
		return errors.Is(err, os.ErrNotExist)
	}
	identity := tailscale.IdentityFromContext(r.Context())
	return wikipage.Authorize(identity, fm) == nil
}

// CalDAV / WebDAV verbs the gateway forwards unconditionally. Gin's
// router matches GET/POST/PUT/DELETE/HEAD/OPTIONS/PATCH but has no
// concept of these WebDAV-specific methods, so the only sane place to
// dispatch them is from middleware that runs before route matching.
const (
	methodPROPFIND   = "PROPFIND"
	methodREPORT     = "REPORT"
	methodMKCALENDAR = "MKCALENDAR"
	methodCOPY       = "COPY"
	methodMOVE       = "MOVE"
	methodPROPPATCH  = "PROPPATCH"
)

// icsExtension is the file extension on per-item CalDAV resource URLs
// (e.g. /<page>/<list>/<uid>.ics). Used to recognize GETs that should
// route to the CalDAV server instead of the wiki's page handler.
const icsExtension = ".ics"

// minICSPathSegments is the smallest number of "/"-separated path
// segments a /<page>/<list>/<uid>.ics URL must have. Anything shorter
// (e.g. /foo/bar.ics) is not an item resource and should fall through
// to the regular page handler.
const minICSPathSegments = 3

// shouldRouteToCalDAV reports whether the gateway should forward a
// request to the CalDAV server instead of letting it hit the regular
// Gin routes. The conditions are:
//
//   - Method is a CalDAV / WebDAV verb (OPTIONS, PROPFIND, REPORT,
//     PUT, DELETE, MKCALENDAR, COPY, MOVE, PROPPATCH).
//   - Method is GET / HEAD AND the path looks like
//     /<page>/<list>/<uid>.ics (3+ segments, last segment ends in
//     ".ics").
//
// OPTIONS is included even though Gin handles it natively because
// CalDAV clients fire OPTIONS as the capability-discovery probe and
// need the DAV / Allow headers the CalDAV server emits.
func shouldRouteToCalDAV(r *http.Request) bool {
	switch r.Method {
	case http.MethodOptions,
		methodPROPFIND,
		methodREPORT,
		http.MethodPut,
		http.MethodDelete,
		methodMKCALENDAR,
		methodCOPY,
		methodMOVE,
		methodPROPPATCH:
		return true
	case http.MethodGet, http.MethodHead:
		return isICSResourcePath(r.URL.Path)
	default:
		return false
	}
}

// isICSResourcePath reports whether p has the shape of a per-item
// CalDAV resource URL (3+ segments, last segment ends in ".ics").
// Reuses the same prefix/trim conventions as
// internal/caldav.parsePath so the gateway and the CalDAV server agree
// on what a per-item URL looks like.
func isICSResourcePath(p string) bool {
	if !strings.HasSuffix(p, icsExtension) {
		return false
	}
	trimmed := strings.TrimPrefix(p, rootPath)
	trimmed = strings.TrimSuffix(trimmed, rootPath)
	if trimmed == "" {
		return false
	}
	segments := strings.Split(trimmed, rootPath)
	return len(segments) >= minICSPathSegments
}

// redirectToCanonicalProfile sends a 302 to the canonical lowercase
// `/profile` route. Used for case variants (Profile, PROFILE) that the
// case-sensitive Gin router would otherwise drop into the catch-all
// `/:page` route — that path resolves a literal page named "profile",
// not the user's personal profile.
func redirectToCanonicalProfile(c *gin.Context) {
	c.Redirect(httpStatusFound, "/profile")
}

func (s *Site) registerRoutes(router *gin.Engine) {
	router.GET("/", func(c *gin.Context) {
		c.Redirect(httpStatusFound, "/"+s.DefaultPage+"/view")
	})

	// `/profile` resolves the current user's identity and redirects to their
	// personal profile page. Registered before the catch-all `/:page` so the
	// router never treats `profile` as an arbitrary page identifier.
	//
	// Gin routing is case-sensitive — `/Profile`, `/PROFILE`, etc. would
	// otherwise fall through to `/:page` and resolve to the literal page
	// named "profile" (after lowercasing) rather than the user's personal
	// profile. Register the exact-case variants too with a 302 to canonical.
	router.GET("/profile", s.handleProfile)
	router.GET("/Profile", redirectToCanonicalProfile)
	router.GET("/PROFILE", redirectToCanonicalProfile)
	router.GET("/trash", s.handleTrashPage)

	router.POST("/uploads", s.handleUpload)
	router.POST("/api/chat-attachments", s.handleChatAttachmentUpload)
	router.GET("/api/chat-attachments/:id", s.handleChatAttachmentServe)
	// Register GET and HEAD so conditional GETs (If-Modified-Since /
	// If-None-Match) and cheap HEAD probes both work — see
	// serveCLIBinary for the validator logic.
	router.GET("/cli/:binary", serveCLIBinary)
	router.HEAD("/cli/:binary", serveCLIBinary)
	router.GET("/extensions/:file", serveExtensionFile)
	router.GET("/manifest.json", s.handlePWAManifest)
	router.GET("/oauth/google/callback", s.handleOAuthGoogleCallback)

	router.GET("/:page", func(c *gin.Context) {
		page := sanitizePageName(c.Param("page"))
		target := path.Join(rootPath, url.PathEscape(page), "view")
		if q := c.Request.URL.RawQuery; q != "" {
			target += "?" + q
		}
		c.Redirect(httpStatusFound, target)
	})
	router.GET("/:page/*command", s.handlePageRequest)
	router.POST("/update", s.handlePageUpdate)
	router.POST("/api/print_label", s.handlePrintLabel)
	router.GET("/api/find_by", s.handleFindBy)
	router.GET("/api/find_by_prefix", s.handleFindByPrefix)
	router.GET("/api/find_by_key_existence", s.handleFindByKeyExistence)
}

// cliBinaryStartTime is the Last-Modified timestamp reported for embedded
// wiki-cli binaries. The binaries are baked into the running server, so they
// cannot change without a restart — capturing process start at package init
// gives clients a stable validator with second-level precision (the precision
// HTTP-date headers carry on the wire).
var cliBinaryStartTime = time.Now().UTC().Truncate(time.Second)

// cliBinaryETagCache memoizes the SHA256-based strong ETag for each embedded
// wiki-cli binary. Hashing a ~45 MB binary takes a noticeable fraction of a
// second; doing it once per binary on first request (rather than for every
// caller) keeps conditional GETs cheap.
var (
	cliBinaryETagCache sync.Map // map[string]string
	cliBinaryETagMu    sync.Mutex
	cliBinaryOpenFile  = static.StaticContent.Open
)

// SetCLIBinaryOpenFileForTesting swaps the embedded CLI binary opener and
// returns a restore function. It lets handler tests cover validator behavior
// without requiring generated release binaries to be present in CI checkouts.
func SetCLIBinaryOpenFileForTesting(openFile func(string) (fs.File, error)) func() {
	previous := cliBinaryOpenFile
	cliBinaryOpenFile = openFile
	cliBinaryETagCache.Clear()
	return func() {
		cliBinaryOpenFile = previous
		cliBinaryETagCache.Clear()
	}
}

// computeCLIBinaryETag returns the cached strong ETag for the given binary
// content, computing it on first call by streaming from the embedded file. The
// ETag is a hex-encoded SHA256 of the bytes wrapped in quotes per RFC 7232.
func computeCLIBinaryETag(binary string) (string, error) {
	if cached, ok := cliBinaryETagCache.Load(binary); ok {
		if etag, isString := cached.(string); isString {
			return etag, nil
		}
	}

	cliBinaryETagMu.Lock()
	defer cliBinaryETagMu.Unlock()

	if cached, ok := cliBinaryETagCache.Load(binary); ok {
		if etag, isString := cached.(string); isString {
			return etag, nil
		}
	}

	file, err := cliBinaryOpenFile("cli/" + binary)
	if err != nil {
		return "", err
	}
	defer func() {
		// nosemgrep: go.error-discarded-with-blank-identifier -- best-effort cleanup after streaming the file into the hash.
		_ = file.Close()
	}()

	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	etag := `"` + hex.EncodeToString(hash.Sum(nil)) + `"`
	actual, _ := cliBinaryETagCache.LoadOrStore(binary, etag)
	if cachedETag, isString := actual.(string); isString {
		return cachedETag, nil
	}
	// Unreachable under normal use: only computeCLIBinaryETag writes the
	// cache and it only ever stores strings. Return the freshly computed
	// value if the cache somehow contains a non-string sentinel.
	return etag, nil
}

func cliBinaryNotModified(r *http.Request, etag string, modTime time.Time) bool {
	if r.Header.Get("If-None-Match") == etag {
		return true
	}
	if r.Header.Get("If-None-Match") != "" {
		return false
	}
	ifModifiedSince := r.Header.Get("If-Modified-Since")
	if ifModifiedSince == "" {
		return false
	}
	clientTime, err := http.ParseTime(ifModifiedSince)
	if err != nil {
		return false
	}
	return !modTime.After(clientTime)
}

func openCLIBinaryReadSeeker(binary string) (io.ReadSeeker, func() error, error) {
	file, err := cliBinaryOpenFile("cli/" + binary)
	if err != nil {
		return nil, nil, err
	}
	readSeeker, ok := file.(io.ReadSeeker)
	if !ok {
		_ = file.Close()
		return nil, nil, fmt.Errorf("embedded cli binary %q is not seekable", binary)
	}
	return readSeeker, file.Close, nil
}

// serveCLIBinary serves pre-built wiki-cli binaries so consumers always
// download the version that matches the running wiki. Binaries are embedded
// in static.StaticContent at build time (see cmd/wiki-cli/generate.go).
//
// The handler emits Last-Modified and strong ETag validators and delegates
// to http.ServeContent, which honors If-Modified-Since / If-None-Match
// (returning 304 Not Modified when the client already has the current
// version) and serves HEAD requests with headers only. This keeps the
// agent-toolbox freshness check (see brendanjerwin/agent-toolbox issue
// referenced from simple_wiki #1056) from re-downloading ~45 MB on every
// invocation.
func serveCLIBinary(c *gin.Context) {
	// path.Base prevents directory traversal; the pattern check guards against
	// requests for arbitrary files in the embedded FS.
	binary := path.Base(c.Param("binary"))
	if !strings.HasPrefix(binary, "wiki-cli-") {
		c.Status(http.StatusNotFound)
		return
	}
	etag, err := computeCLIBinaryETag(binary)
	if err != nil {
		c.Status(http.StatusNotFound)
		return
	}

	c.Header("ETag", etag)
	c.Header("Last-Modified", cliBinaryStartTime.Format(http.TimeFormat))
	c.Header(contentDispositionHeader, fmt.Sprintf(`attachment; filename="%s"`, binary))
	c.Header("Content-Type", "application/octet-stream")

	if cliBinaryNotModified(c.Request, etag, cliBinaryStartTime) {
		c.Status(http.StatusNotModified)
		return
	}

	content, closeContent, err := openCLIBinaryReadSeeker(binary)
	if err != nil {
		c.Status(http.StatusNotFound)
		return
	}
	defer func() {
		// nosemgrep: go.error-discarded-with-blank-identifier -- response cleanup happens after ServeContent has taken ownership of reporting errors.
		_ = closeContent()
	}()

	// http.ServeContent handles If-Modified-Since, If-None-Match, HEAD, and
	// Range requests. It sets Last-Modified from the modTime argument and
	// respects any ETag we have already written to the header.
	http.ServeContent(c.Writer, c.Request, binary, cliBinaryStartTime, content)
}

// serveExtensionFile serves browser extension files (Chrome MV3 zip, unsigned
// Firefox XPI packages, and Firefox update manifests). Built by
// extensions/online-order-recorder/generate.go and embedded in
// static.StaticContent at build time.
func serveExtensionFile(c *gin.Context) {
	serveExtensionFileFromFS(c, static.StaticContent)
}

func serveExtensionFileFromFS(c *gin.Context, fsys fs.ReadFileFS) {
	file := path.Base(c.Param("file"))

	switch file {
	case "simple-wiki-companion-chrome.zip":
		serveExtensionAttachment(c, fsys, file, "application/zip")

	case "simple-wiki-companion.xpi":
		serveExtensionAttachment(c, fsys, file, "application/x-xpinstall")

	case "updates.json":
		versionBytes, err := fsys.ReadFile("extensions/version.txt")
		if err != nil {
			c.Status(http.StatusNotFound)
			return
		}
		version := strings.TrimSpace(string(versionBytes))
		baseURL := requestBaseURL(c)

		updatesJSON := fmt.Sprintf(`{
  "addons": {
    "simple-wiki-companion@simple-wiki": {
      "updates": [
        {
          "version": %q,
          "update_link": "%s/extensions/simple-wiki-companion.xpi"
        }
      ]
    }
  }
}`, version, baseURL)

		c.Data(http.StatusOK, "application/json", []byte(updatesJSON))

	default:
		c.Status(http.StatusNotFound)
	}
}

func serveExtensionAttachment(c *gin.Context, fsys fs.ReadFileFS, file, contentType string) {
	data, err := fsys.ReadFile("extensions/" + file)
	if err != nil {
		c.Status(http.StatusNotFound)
		return
	}
	c.Header(contentDispositionHeader, fmt.Sprintf(`attachment; filename="%s"`, file))
	c.Data(http.StatusOK, contentType, data)
}

func (s *Site) loadTemplate() multitemplate.Render {
	r := multitemplate.New()

	tmplMessage, err := template.New(indexTemplateName).Funcs(template.FuncMap{
		"sniffContentType": s.sniffContentType,
	}).Parse(string(static.IndexTemplate))
	if err != nil {
		panic(err)
	}

	r.Add(indexTemplateName, tmplMessage)

	tmplBare, err := template.New(bareTemplateName).Funcs(template.FuncMap{
		"sniffContentType": s.sniffContentType,
	}).Parse(string(static.BareTemplate))
	if err != nil {
		panic(err)
	}

	r.Add(bareTemplateName, tmplBare)

	return r
}

func getSetSessionID(c *gin.Context, logger *lumber.ConsoleLogger) (sid string) {
	var (
		session = sessions.Default(c)
		v       = session.Get("sid")
	)
	if v != nil {
		if sidStr, ok := v.(string); ok {
			sid = sidStr
		}
	}
	if v == nil || sid == "" {
		// Each byte becomes two hex characters, so we need half the number of bytes as the desired string length.
		// We add 1 and divide by 2 to handle both even and odd lengths correctly.
		byteLength := (maxSecretAttempts + 1) / 2
		b := make([]byte, byteLength)
		if _, err := rand.Read(b); err != nil {
			panic(fmt.Sprintf("failed to generate random string: %v", err))
		}
		sid = hex.EncodeToString(b)
		// Trim the string to the exact desired length, as we may have generated one extra character for odd lengths.
		if len(sid) > maxSecretAttempts {
			sid = sid[:maxSecretAttempts]
		}
		session.Set("sid", sid)
		if err := session.Save(); err != nil {
			logger.Error("Failed to save session: %v", err)
		}
	}
	return sid
}

func (s *Site) handlePageRequest(c *gin.Context) {
	page := sanitizePageName(c.Param("page"))
	command := c.Param("command")

	// Handle special pages (favicon, static, uploads)
	if s.handleSpecialPages(c, page, command) {
		return
	}

	if len(command) < 2 {
		c.Redirect(httpStatusFound, path.Join(rootPath, url.PathEscape(page), "view"))
		return
	}

	p, err := s.readOrInitPage(page, c.Request)
	if err != nil {
		s.Logger.Error("Failed to initialize page '%s': %v", page, err)
		c.String(http.StatusInternalServerError, "Failed to initialize page")
		return
	}

	// Authorize against the page's wiki.authorization rules. Brand-new pages
	// (no frontmatter on disk yet) are wide open — the creator becomes the
	// owner via subsequent saves.
	if !p.IsNew() {
		fm, fmErr := p.GetFrontMatter()
		if fmErr != nil {
			s.Logger.Error("Failed to read frontmatter for authorization check on '%s': %v", page, fmErr)
			c.String(http.StatusInternalServerError, "Failed to read page frontmatter")
			return
		}
		if wikipage.Authorize(tailscale.IdentityFromContext(c.Request.Context()), fm) != nil {
			c.String(http.StatusForbidden, "access denied by wiki.authorization rules")
			return
		}
	}

	if command == "/bare" {
		s.renderBareApp(c, page, p)
		return
	}

	// Render the page content
	s.renderPageContent(c, page, command, p)
}

func (s *Site) handleTrashPage(c *gin.Context) {
	templateData := s.buildTemplateData("trash", "/view", DirectoryListing{}, nil, "", c, false)
	templateData["TrashPage"] = true
	templateData["ViewPage"] = false
	templateData["IsSystemPage"] = true
	c.HTML(http.StatusOK, indexTemplateName, templateData)
}

// handleSpecialPages handles special page routes (favicon, static, uploads)
// Returns true if the request was handled
func (s *Site) handleSpecialPages(c *gin.Context, page, command string) bool {
	switch page {
	case "favicon.ico":
		s.handleFavicon(c)
		return true
	case "static":
		s.handleStatic(c, command)
		return true
	case uploadsPage:
		s.handleUploads(c, command)
		return true
	default:
		return false
	}
}

// renderBareApp serves the bare app-mode shell: only the page app, no wiki
// chrome, no prose. It 404s when the page has no wiki-page-app fence — the
// bare URL is meaningless for a plain page. Responses are no-store so page
// edits surface immediately in an installed (standalone) instance.
func (s *Site) renderBareApp(c *gin.Context, page string, p *wikipage.Page) {
	_, _, hasPageApp := wikipage.SplitPageAppFences(p.Text)
	if !hasPageApp {
		c.Header(cacheControlHeader, headerCacheControlNoStore)
		c.String(http.StatusNotFound, "Page %s has no page app to show in bare mode.", page)
		return
	}

	identity := tailscale.IdentityFromContext(c.Request.Context())
	appTitle := s.pageAppName(wikipage.PageIdentifier(page))
	c.Header(cacheControlHeader, headerCacheControlNoStore)
	// Manifest-only PWA install (docs/proj-pwa.md): the bare shell links a
	// per-page manifest whose start_url is this page's bare URL.
	c.HTML(http.StatusOK, bareTemplateName, gin.H{
		"Page":        page,
		"AppTitle":    appTitle,
		"Username":    identity.LoginName(),
		"CustomCSS":   len(s.CSS) > 0,
		"WikiBaseURL": requestBaseURL(c),
	})
}

// renderPageContent handles the final page content rendering
func (s *Site) renderPageContent(c *gin.Context, page, command string, p *wikipage.Page) {
	rawText, contentHTML := s.getPageContent(p)
	// Composition (Addendum 22): the fence lives in the page body; the
	// rendered contentHTML is the prose remainder (the template choke
	// points stripped the fence). The host element is prepended in the
	// template when HasPageApp is set — app above prose, never XOR.
	_, _, hasPageApp := wikipage.SplitPageAppFences(rawText)
	contentHTML = fmt.Appendf(nil, "<article class='content' id='%s'>%s</article>", page, string(contentHTML))
	if s.handleRawContent(c, command, p, rawText) {
		return
	}

	if s.handleFrontmatter(c, command, p) {
		return
	}

	directoryListing, command, err := s.getDirectoryEntries(page, command)
	if err != nil {
		// Gin's AbortWithError returns the same error for chaining; we already passed it in.
		// nosemgrep: go.error-discarded-with-blank-identifier
		_ = c.AbortWithError(http.StatusInternalServerError, err)
		return
	}

	templateData := s.buildTemplateData(page, command, directoryListing, contentHTML, rawText, c, hasPageApp)
	c.HTML(http.StatusOK, indexTemplateName, templateData)
}

func (*Site) getPageContent(p *wikipage.Page) (rawText string, contentHTML []byte) {
	rawText = p.Text
	contentHTML = p.RenderedPage
	return rawText, contentHTML
}

func (s *Site) getDirectoryEntries(page, command string) (DirectoryListing, string, error) {
	var listing DirectoryListing
	if page == "ls" {
		command = "/view"
		var dirErr error
		listing, dirErr = s.DirectoryList()
		if dirErr != nil {
			return DirectoryListing{}, command, dirErr
		}
	}
	if page == uploadsPage {
		command = "/view"
		entries, err := s.UploadList()
		if err != nil {
			return DirectoryListing{}, command, err
		}
		listing.Entries = entries
	}
	return listing, command, nil
}

func (s *Site) buildTemplateData(page, command string, listing DirectoryListing, contentHTML []byte, rawText string, c *gin.Context, hasPageApp bool) gin.H {
	identity := tailscale.IdentityFromContext(c.Request.Context())
	return gin.H{
		"EditPage": command[0:2] == "/e", // /edit
		"ViewPage": command[0:2] == "/v", // /view
		"ReadPage": command[0:2] == "/r", // /read
		"DontKnowPage": command[0:2] != "/e" &&
			command[0:2] != "/v" &&
			command[0:2] != "/l" &&
			command[0:2] != "/r",
		"DirectoryPage":    page == "ls" || page == uploadsPage,
		"UploadPage":       page == uploadsPage,
		"DirectoryEntries": listing.Entries,
		"DirectoryErrors":  listing.ReadErrors,
		"Page":             page,
		"RenderedPage":     template.HTML([]byte(contentHTML)),
		"RawPage":          rawText,
		"Route":            "/" + page + command,
		"HasDotInName":     strings.Contains(page, "."),
		"RecentlyEdited":   getRecentlyEdited(page, c, s.Logger),
		"CustomCSS":        len(s.CSS) > 0,
		"Debounce":         s.Debounce,
		"ChatPersona":      s.ChatPersona,
		"Date":             time.Now().Format("2006-01-02"),
		"UnixTime":         time.Now().Unix(),
		"AllowFileUploads": s.Fileuploads,
		"MaxUploadMB":      s.MaxUploadSize,
		"WikiBaseURL":      requestBaseURL(c),
		"Username":         identity.LoginName(),
		"IsSystemPage":     s.isSystemPage(page),
		"HasPageApp":       hasPageApp,
	}
}

// isSystemPage reports whether the given page identifier refers to a page
// flagged `system = true` in its frontmatter (sourced from the embedded help
// corpus). The check is best-effort — if the page can't be read we assume
// not-system rather than blocking the render.
func (s *Site) isSystemPage(page string) bool {
	_, fm, err := s.ReadFrontMatter(wikipage.PageIdentifier(page))
	if err != nil {
		return false
	}
	return wikipage.IsSystemPage(fm)
}

// getRecentlyEdited returns the per-user list of recently visited pages,
// recorded in the user's cookie session. Despite the misleading name, this is
// driven by GET visits (in handlePageRequest), not by writes — and the list
// is private to each browser session, never aggregated globally.
//
// Issue #980 asked us to "filter system-page writes out of the recent-changes
// feed (or mark them specially) — startup overwrites would otherwise dominate
// the feed on every deploy." The concern there assumed a global, write-driven
// feed. Because this implementation is session-only and visit-driven, startup
// syspage.Sync writes cannot pollute it: the only way a system page lands in
// any user's list is if that user navigates to it themselves. No filter is
// applied here for that reason. If a global recent-changes feed is added in
// the future, that surface should call syspage.IsSystemPage to skip system
// pages.
func getRecentlyEdited(title string, c *gin.Context, logger *lumber.ConsoleLogger) []string {
	session := sessions.Default(c)
	var recentlyEdited string
	v := session.Get("recentlyEdited")
	editedThings := []string{}
	if v == nil {
		recentlyEdited = title
	} else {
		if recentlyEditedStr, ok := v.(string); ok {
			editedThings = strings.Split(recentlyEditedStr, "|||")
			if !slices.Contains(editedThings, title) {
				recentlyEdited = recentlyEditedStr + "|||" + title
			} else {
				recentlyEdited = recentlyEditedStr
			}
		}
	}
	session.Set("recentlyEdited", recentlyEdited)
	if err := session.Save(); err != nil {
		logger.Error("Failed to save session: %v", err)
	}
	editedThingsWithoutCurrent := make([]string, len(editedThings))
	i := 0
	for _, thing := range editedThings {
		if thing == title {
			continue
		}
		if strings.Contains(thing, "icon-") {
			continue
		}
		editedThingsWithoutCurrent[i] = thing
		i++
	}
	return editedThingsWithoutCurrent[:i]
}

// PageUpdateRequest represents the JSON structure for page update requests
type PageUpdateRequest struct {
	Page      string `json:"page"`
	NewText   string `json:"new_text"`
	FetchedAt int64  `json:"fetched_at"`
}

func (s *Site) handlePageUpdate(c *gin.Context) {
	var json PageUpdateRequest
	err := c.BindJSON(&json)
	if err != nil {
		s.Logger.Trace("Failed to bind JSON in handlePageUpdate: %v", err)
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "Wrong JSON"})
		return
	}
	if s.MaxDocumentSize > 0 && uint(len(json.NewText)) > s.MaxDocumentSize {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "Too much"})
		return
	}
	if len(json.Page) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "Must specify `page`"})
		return
	}
	s.Logger.Trace("Update: %v", json)
	p, err := s.ReadPage(wikipage.PageIdentifier(json.Page))
	if err != nil {
		s.Logger.Error("Failed to open page %s for update: %v", json.Page, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "Failed to open page"})
		return
	}

	// Authorize against the existing page's wiki.authorization. Brand-new
	// pages have no existing rules to enforce — the first save establishes
	// ownership.
	if !p.IsNew() {
		fm, fmErr := p.GetFrontMatter()
		if fmErr != nil {
			s.Logger.Error("Failed to read frontmatter for authorization check on '%s': %v", json.Page, fmErr)
			c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "Failed to read page frontmatter"})
			return
		}
		if wikipage.Authorize(tailscale.IdentityFromContext(c.Request.Context()), fm) != nil {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "access denied by wiki.authorization rules"})
			return
		}
	}

	unixTime := time.Now().Unix()
	if json.FetchedAt > 0 && p.IsModifiedSince(json.FetchedAt) {
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "Refusing to overwrite others' work", "unix_time": unixTime})
		return
	}

	p.Text = json.NewText
	err = s.savePageAndIndex(p)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error(), "unix_time": unixTime})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "Saved", "unix_time": unixTime})
}

func (s *Site) handleUpload(c *gin.Context) {
	if !s.Fileuploads {
		// Gin's AbortWithError returns the same error for chaining; the abort itself is the side effect.
		// nosemgrep: go.error-discarded-with-blank-identifier
		_ = c.AbortWithError(http.StatusInternalServerError, errors.New("uploads are disabled on this server"))
		return
	}

	file, info, err := c.Request.FormFile("file")
	if err != nil {
		// Gin's AbortWithError returns the same error for chaining; we already passed it in.
		// nosemgrep: go.error-discarded-with-blank-identifier
		_ = c.AbortWithError(http.StatusInternalServerError, err)
		s.Logger.Error(uploadFailureMessage, err.Error())
		return
	}
	defer func() { _ = file.Close() }()

	fileInfo, err := s.FileStorer.Store(file)
	if err != nil {
		// Gin's AbortWithError returns the same error for chaining; we already passed it in.
		// nosemgrep: go.error-discarded-with-blank-identifier
		_ = c.AbortWithError(http.StatusInternalServerError, err)
		s.Logger.Error(uploadFailureMessage, err.Error())
		return
	}

	identity := tailscale.IdentityFromContext(c.Request.Context())
	s.Logger.Info("[AUDIT] upload | file: %q | user: %q", info.Filename, identity.ForLog())

	c.Header("Location", "/uploads/"+fileInfo.Hash+"?filename="+url.QueryEscape(info.Filename))
}

func (*Site) handleFavicon(c *gin.Context) {
	data, _ := static.StaticContent.ReadFile("img/favicon/favicon.ico")
	c.Data(http.StatusOK, contentTypeFromName("img/favicon/favicon.ico"), data)
}

// handlePWAManifest serves a per-page-app web app manifest so a bare-mode
// page app installs as a standalone app (start_url is the app's own bare
// URL). Manifest-only by project decision — no service worker
// (docs/proj-pwa.md). Requires ?page=<identifier>; anything else is a
// bad request rather than a guessed site-wide manifest.
func (s *Site) handlePWAManifest(c *gin.Context) {
	page := c.Query("page")
	if page == "" {
		c.String(http.StatusBadRequest, "manifest.json requires ?page=<identifier>")
		return
	}

	name := s.pageAppName(wikipage.PageIdentifier(page))
	c.Header(cacheControlHeader, headerCacheControlNoStore)
	c.JSON(http.StatusOK, gin.H{
		"name":             name,
		"short_name":       name,
		"description":      "Page app: " + name,
		"start_url":        "/" + page + "/bare",
		"scope":            "/" + page + "/bare/", // page-path scope: the installed app covers only its own app surface
		"display":          "standalone",
		"background_color": "#ffffff",
		"theme_color":      "#ffffff",
		"icons": []gin.H{
			{"src": "/static/img/pwa/icon-192.png", "sizes": "192x192", "type": "image/png"},
			{"src": "/static/img/pwa/icon-512.png", "sizes": "512x512", "type": "image/png"},
		},
	})
}

// pageAppName resolves a page app's manifest display name: the page title
// from frontmatter when set, otherwise the raw page identifier. No
// invented fallbacks — the identifier is the honest default.
func (s *Site) pageAppName(identifier wikipage.PageIdentifier) string {
	_, fm, err := s.ReadFrontMatter(identifier)
	if err != nil {
		return string(identifier)
	}
	if title, ok := fm["title"].(string); ok && title != "" {
		return title
	}
	return string(identifier)
}

func (s *Site) handleStatic(c *gin.Context, command string) {
	filename := strings.TrimPrefix(command, "/")
	var data []byte
	if filename == "css/custom.css" {
		data = s.CSS
	} else {
		var errAssset error
		data, errAssset = static.StaticContent.ReadFile(filename)
		if errAssset != nil {
			c.String(http.StatusNotFound, "Could not find data")
			return
		}
	}
	// JS modules are cached aggressively by browsers; bust the cache so new
	// builds load on refresh instead of serving a stale bundle.
	if strings.HasSuffix(filename, ".js") {
		c.Header(cacheControlHeader, "no-cache, must-revalidate")
	}
	c.Data(http.StatusOK, contentTypeFromName(filename), data)
}

func (s *Site) handleUploads(c *gin.Context, command string) {
	if len(command) != 0 && command != rootPath && command != "/edit" {
		command = command[1:]

		// Reject path traversal and other malicious input
		if strings.Contains(command, "\x00") || strings.Contains(command, "..") {
			c.AbortWithStatus(http.StatusBadRequest)
			return
		}

		if !strings.HasSuffix(command, ".upload") {
			command = command + ".upload"
		}
		pathname := path.Join(s.PathToData, command)

		// Verify the resolved path is within PathToData (not the directory itself)
		cleanPath := filepath.Clean(pathname)
		cleanDataPath := filepath.Clean(s.PathToData)
		if !strings.HasPrefix(cleanPath, cleanDataPath+string(filepath.Separator)) {
			c.AbortWithStatus(http.StatusBadRequest)
			return
		}

		c.Header(
			contentDispositionHeader,
			"inline; filename=\""+c.DefaultQuery("filename", "upload")+"\"",
		)
		c.File(pathname)
		return
	}
	if !s.Fileuploads {
		// Gin's AbortWithError returns the same error for chaining; the abort itself is the side effect.
		// nosemgrep: go.error-discarded-with-blank-identifier
		_ = c.AbortWithError(http.StatusInternalServerError, errors.New("uploads are disabled on this server"))
		return
	}
}

func (*Site) handleRawContent(c *gin.Context, command string, p *wikipage.Page, rawText string) bool {
	if len(command) > maxContentLength && command[0:maxContentLength] == "/ra" {
		c.Writer.Header().Set("Content-Type", mimeTextPlain)
		c.Writer.Header().Set("Access-Control-Allow-Origin", "*")
		c.Writer.Header().Set("Access-Control-Max-Age", "86400")
		c.Writer.Header().Set("Access-Control-Allow-Methods", "POST, GET, OPTIONS, PUT, DELETE, UPDATE")
		c.Writer.Header().Set("Access-Control-Allow-Headers", "Content-Type, Content-Length, Accept-Encoding, X-CSRF-Token, Authorization, X-Max")
		c.Writer.Header().Set("Access-Control-Allow-Credentials", "true")
		c.Data(httpStatusOK, contentTypeFromName(p.Identifier), []byte(rawText))
		return true
	}
	return false
}

func (*Site) handleFrontmatter(c *gin.Context, command string, p *wikipage.Page) bool {
	if strings.HasPrefix(command, "/frontmatter") {
		c.Data(http.StatusOK, gin.MIMEJSON, p.FrontmatterJSON)
		return true
	}
	return false
}

func init() {
	for _, m := range [][2]string{
		{".md", "text/markdown"},
		{".heic", "image/heic"},
		{".heif", "image/heif"},
		{".woff2", "font/woff2"},
		{".ttf", "font/ttf"},
	} {
		if err := mime.AddExtensionType(m[0], m[1]); err != nil {
			log.Fatalf("failed to register %s MIME type: %v", m[0], err)
		}
	}
}

func contentTypeFromName(filename string) string {
	ext := filepath.Ext(filename)
	if ext == "" {
		return mimeTextPlain
	}
	mimeType := mime.TypeByExtension(ext)
	if mimeType == "" {
		return mimeTextPlain
	}
	return mimeType
}

// sanitizePageName strips leading forward slashes and backslashes from a wiki
// page name. This prevents path traversal and, as defense-in-depth, removes
// characters that could produce a protocol-relative URL (e.g. "//evil.com") if
// the sanitized name were ever used un-encoded in a URL. The primary open-redirect
// defense in redirect URLs is url.PathEscape, which percent-encodes all special
// characters so that no injected character can be interpreted as URL syntax.
func sanitizePageName(page string) string {
	return strings.TrimLeft(page, "/\\")
}

// requestBaseURL derives the base URL (scheme://host) from the request context.
// It checks TLS state and the X-Forwarded-Proto header to determine the scheme.
func requestBaseURL(c *gin.Context) string {
	scheme := "http"
	if c.Request.TLS != nil {
		scheme = "https"
	}
	if fwdProto := c.GetHeader("X-Forwarded-Proto"); fwdProto != "" {
		scheme = fwdProto
	}
	return scheme + "://" + c.Request.Host
}

// Test helper functions to expose private functions for testing

// GetSetSessionIDForTesting exposes getSetSessionID for testing
func GetSetSessionIDForTesting(c *gin.Context, logger *lumber.ConsoleLogger) string {
	return getSetSessionID(c, logger)
}

// GetRecentlyEditedForTesting exposes getRecentlyEdited for testing
func GetRecentlyEditedForTesting(title string, c *gin.Context, logger *lumber.ConsoleLogger) []string {
	return getRecentlyEdited(title, c, logger)
}

// RequestBaseURLForTesting exposes requestBaseURL for testing
func RequestBaseURLForTesting(c *gin.Context) string {
	return requestBaseURL(c)
}

// SanitizePageNameForTesting exposes sanitizePageName for testing
func SanitizePageNameForTesting(page string) string {
	return sanitizePageName(page)
}

// ContentTypeFromNameForTesting exposes contentTypeFromName for testing
func ContentTypeFromNameForTesting(filename string) string {
	return contentTypeFromName(filename)
}
