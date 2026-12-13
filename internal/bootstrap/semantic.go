package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/brendanjerwin/simple_wiki/index/semantic"
	grpcapi "github.com/brendanjerwin/simple_wiki/internal/grpc/api/v1"
	"github.com/brendanjerwin/simple_wiki/server"
	"github.com/brendanjerwin/simple_wiki/wikipage"
	"github.com/jcelliott/lumber"
)

const (
	envSemanticSearchEnabled  = "SIMPLE_WIKI_SEMANTIC_SEARCH_ENABLED"
	envOmniRouteBaseURL       = "SIMPLE_WIKI_OMNIROUTE_BASE_URL"
	envOmniRouteAPIKey        = "SIMPLE_WIKI_OMNIROUTE_API_KEY"
	envEmbedModel             = "SIMPLE_WIKI_EMBED_MODEL"
	envQdrantAddr             = "SIMPLE_WIKI_QDRANT_ADDR"
	envQdrantAPIKey           = "SIMPLE_WIKI_QDRANT_API_KEY"
	envQdrantUseTLS           = "SIMPLE_WIKI_QDRANT_USE_TLS"
	envQdrantCollection       = "SIMPLE_WIKI_QDRANT_COLLECTION"
	envEmbedMode              = "SIMPLE_WIKI_EMBED_MODE"
	envEmbedScoreThreshold    = "SIMPLE_WIKI_EMBED_SCORE_THRESHOLD"
	envEmbedChunkTargetChars  = "SIMPLE_WIKI_EMBED_CHUNK_TARGET_CHARS"
	envEmbedChunkOverlapChars = "SIMPLE_WIKI_EMBED_CHUNK_OVERLAP_CHARS"
	defaultSemanticCollection = "wiki_chunks"
	defaultChunkTargetChars   = 1600
	defaultChunkOverlapChars  = 200
	float32BitSize            = 32
	semanticQueryEmbedTimeout = 2 * time.Second
	semanticIndexEmbedTimeout = 30 * time.Second
	semanticIndexMaxBackoff   = 15 * time.Second
)

// parsedSemanticEnv holds environment values read from SIMPLE_WIKI_* vars.
// Required operational endpoints, keys, model aliases, and Qdrant addresses are
// never hardcoded; if any required value is absent, enabled stays false.
type parsedSemanticEnv struct {
	enabled           bool
	missingRequired   []string
	omniRouteBaseURL  string
	omniRouteAPIKey   string
	embedModel        string
	qdrantAddr        string
	qdrantAPIKey      string
	qdrantUseTLS      bool
	qdrantCollection  string
	embedMode         semantic.EmbeddingMode
	scoreThreshold    *float32
	chunkTargetChars  int
	chunkOverlapChars int
}

func parseEnvBool(raw string) (bool, error) {
	trimmed := strings.TrimSpace(strings.ToLower(raw))
	if trimmed == "" {
		return false, nil
	}
	switch trimmed {
	case "true", "1", "yes":
		return true, nil
	case "false", "0", "no":
		return false, nil
	default:
		return false, fmt.Errorf("invalid boolean value %q", raw)
	}
}

func parseSemanticEnv(lookup func(string) string) (parsedSemanticEnv, error) {
	enabled, err := parseEnvBool(lookup(envSemanticSearchEnabled))
	if err != nil {
		return parsedSemanticEnv{}, fmt.Errorf("%s: %w", envSemanticSearchEnabled, err)
	}
	if !enabled {
		return parsedSemanticEnv{enabled: false}, nil
	}

	env := parsedSemanticEnv{
		enabled:           true,
		omniRouteBaseURL:  strings.TrimSpace(lookup(envOmniRouteBaseURL)),
		omniRouteAPIKey:   strings.TrimSpace(lookup(envOmniRouteAPIKey)),
		embedModel:        strings.TrimSpace(lookup(envEmbedModel)),
		qdrantAddr:        strings.TrimSpace(lookup(envQdrantAddr)),
		qdrantAPIKey:      strings.TrimSpace(lookup(envQdrantAPIKey)),
		qdrantCollection:  strings.TrimSpace(lookup(envQdrantCollection)),
		embedMode:         semantic.EmbeddingModeMultiVector,
		chunkTargetChars:  defaultChunkTargetChars,
		chunkOverlapChars: defaultChunkOverlapChars,
	}

	if env.omniRouteBaseURL == "" {
		env.missingRequired = append(env.missingRequired, envOmniRouteBaseURL)
	}
	if env.omniRouteAPIKey == "" {
		env.missingRequired = append(env.missingRequired, envOmniRouteAPIKey)
	}
	if env.embedModel == "" {
		env.missingRequired = append(env.missingRequired, envEmbedModel)
	}
	if env.qdrantAddr == "" {
		env.missingRequired = append(env.missingRequired, envQdrantAddr)
	}
	if len(env.missingRequired) > 0 {
		env.enabled = false
		return env, nil
	}

	if err := parseOptionalSemanticEnv(lookup, &env); err != nil {
		return parsedSemanticEnv{}, err
	}
	return env, nil
}

func parseOptionalSemanticEnv(lookup func(string) string, env *parsedSemanticEnv) error {
	if env.qdrantCollection == "" {
		env.qdrantCollection = defaultSemanticCollection
	}

	useTLS, err := parseEnvBool(lookup(envQdrantUseTLS))
	if err != nil {
		return fmt.Errorf("%s: %w", envQdrantUseTLS, err)
	}
	env.qdrantUseTLS = useTLS

	if rawMode := strings.TrimSpace(strings.ToLower(lookup(envEmbedMode))); rawMode != "" {
		switch semantic.EmbeddingMode(rawMode) {
		case semantic.EmbeddingModeMultiVector, semantic.EmbeddingModeDense:
			env.embedMode = semantic.EmbeddingMode(rawMode)
		default:
			return fmt.Errorf("%s: unsupported mode %q (expected multivector or dense)", envEmbedMode, rawMode)
		}
	}

	if rawThreshold := strings.TrimSpace(lookup(envEmbedScoreThreshold)); rawThreshold != "" {
		val, parseErr := strconv.ParseFloat(rawThreshold, float32BitSize)
		if parseErr != nil {
			return fmt.Errorf("%s: invalid float %q: %w", envEmbedScoreThreshold, rawThreshold, parseErr)
		}
		f32 := float32(val)
		env.scoreThreshold = &f32
	}

	if rawTarget := strings.TrimSpace(lookup(envEmbedChunkTargetChars)); rawTarget != "" {
		val, parseErr := strconv.Atoi(rawTarget)
		if parseErr != nil || val <= 0 {
			return fmt.Errorf("%s: must be a positive integer, got %q", envEmbedChunkTargetChars, rawTarget)
		}
		env.chunkTargetChars = val
	}

	if rawOverlap := strings.TrimSpace(lookup(envEmbedChunkOverlapChars)); rawOverlap != "" {
		val, parseErr := strconv.Atoi(rawOverlap)
		if parseErr != nil || val < 0 {
			return fmt.Errorf("%s: must be a non-negative integer, got %q", envEmbedChunkOverlapChars, rawOverlap)
		}
		env.chunkOverlapChars = val
	}

	return nil
}

// setupSemanticSearch reads SIMPLE_WIKI_* env vars and, when enabled and fully
// configured, constructs the semantic index operator, attaches it to
// Site.IndexCoordinator and grpcAPIServer, and schedules startup reconciliation
// once frontmatter indexing completes.
//
// When disabled or missing required env vars, it logs graceful absence and
// returns a nil cleanup function with zero network activity.
func setupSemanticSearch(
	site *server.Site,
	grpcAPIServer *grpcapi.Server,
	logger *lumber.ConsoleLogger,
) (func(), error) {
	env, err := parseSemanticEnv(os.Getenv)
	if err != nil {
		return nil, fmt.Errorf("parse semantic search environment: %w", err)
	}
	if !env.enabled {
		if len(env.missingRequired) > 0 {
			logger.Info(
				"Semantic search not configured (missing required env vars: %s); semantic search disabled.",
				strings.Join(env.missingRequired, ", "),
			)
		} else {
			logger.Info("Semantic search disabled (%s not enabled).", envSemanticSearchEnabled)
		}
		return nil, nil
	}

	chunker, err := semantic.NewChunker(env.chunkTargetChars, env.chunkOverlapChars)
	if err != nil {
		return nil, fmt.Errorf("create semantic chunker: %w", err)
	}

	embedder, err := semantic.NewOmniRouteEmbedder(
		env.omniRouteBaseURL,
		env.omniRouteAPIKey,
		env.embedModel,
		env.embedMode,
		semanticQueryEmbedTimeout,
		semanticIndexEmbedTimeout,
		semanticIndexMaxBackoff,
		nil,
	)
	if err != nil {
		return nil, fmt.Errorf("create OmniRoute embedder: %w", err)
	}

	store, err := semantic.NewQdrantStore(
		env.qdrantAddr,
		env.qdrantAPIKey,
		env.qdrantUseTLS,
		env.qdrantCollection,
		semantic.DefaultQdrantQueryTimeout,
		semantic.DefaultQdrantIndexTimeout,
	)
	if err != nil {
		return nil, fmt.Errorf("create Qdrant store: %w", err)
	}

	semanticIdx, err := semantic.NewIndex(site, chunker, embedder, store, env.scoreThreshold)
	if err != nil {
		if closeErr := store.Close(); closeErr != nil {
			logger.Warn("Error closing Qdrant store after semantic index creation failure: %v", closeErr)
		}
		return nil, fmt.Errorf("create semantic index: %w", err)
	}

	return wireSemanticIndex(site, grpcAPIServer, semanticIdx, logger)
}

// wireSemanticIndex attaches a constructed semantic.Index to the site's
// IndexCoordinator fan-out, exposes it on the gRPC API server, registers the
// startup backfill callback on frontmatter readiness, and returns a shutdown
// cleanup function.
func wireSemanticIndex(
	site *server.Site,
	grpcAPIServer *grpcapi.Server,
	semanticIdx *semantic.Index,
	logger *lumber.ConsoleLogger,
) (func(), error) {
	if err := site.IndexCoordinator.SetSemanticIndex(semanticIdx); err != nil {
		if closeErr := semanticIdx.Close(); closeErr != nil {
			logger.Warn("Error closing semantic index after registration failure: %v", closeErr)
		}
		return nil, fmt.Errorf("register semantic index with coordinator: %w", err)
	}
	grpcAPIServer.WithSemanticSearcher(semanticIdx)

	backfillCtx, cancelBackfill := context.WithCancel(context.Background())
	site.OnFrontmatterReady(func() {
		go runSemanticBackfill(backfillCtx, site, semanticIdx, logger)
	})

	logger.Info("Semantic search enabled (model alias configured via %s)", envEmbedModel)

	return func() {
		cancelBackfill()
		if closeErr := semanticIdx.Close(); closeErr != nil {
			logger.Warn("Error closing semantic index: %v", closeErr)
		}
	}, nil
}

func runSemanticBackfill(
	ctx context.Context,
	site *server.Site,
	semanticIdx *semantic.Index,
	logger *lumber.ConsoleLogger,
) {
	if ctx.Err() != nil {
		return
	}

	listing, err := site.DirectoryList()
	if err != nil {
		logger.Warn("Semantic backfill failed listing pages: %v", err)
		return
	}

	pageIDs := make([]wikipage.PageIdentifier, 0, len(listing.Entries))
	for _, entry := range listing.Entries {
		if entry.Name() != "" {
			pageIDs = append(pageIDs, wikipage.PageIdentifier(entry.Name()))
		}
	}

	stats, err := semanticIdx.PlanBackfill(ctx, pageIDs)
	if err != nil {
		if errors.Is(err, semantic.ErrSchemaMismatch) {
			logger.Error("Semantic backfill halted due to Qdrant schema mismatch: %v", err)
			return
		}
		if ctx.Err() == nil {
			logger.Warn("Semantic backfill planning failed (index remains unready until next restart/write): %v", err)
		}
		return
	}
	if len(stats.SkippedInvalidIdentifiers) > 0 {
		logger.Warn(
			"Skipping %d page(s) whose identifiers cannot be indexed: %q",
			len(stats.SkippedInvalidIdentifiers), stats.SkippedInvalidIdentifiers,
		)
	}

	if stats.PageReadErrors > 0 || stats.OrphanDeleteErrors > 0 {
		logger.Warn(
			"Semantic backfill reconciliation encountered non-fatal errors (page_read_errors=%d, orphan_delete_errors=%d)",
			stats.PageReadErrors, stats.OrphanDeleteErrors,
		)
	}

	if len(stats.PagesToIndex) == 0 {
		semanticIdx.MarkReady()
		logger.Info(
			"Semantic index ready (%d pages scanned, 0 pages needed re-embedding, %d orphans deleted)",
			stats.PagesScanned, stats.OrphansDeleted,
		)
		return
	}

	logger.Info(
		"Enqueuing semantic backfill for %d/%d pages (%d orphans deleted)",
		len(stats.PagesToIndex), stats.PagesScanned, stats.OrphansDeleted,
	)
	enqueueErr := site.IndexCoordinator.EnqueueSemanticBackfill(stats.PagesToIndex, func() {
		semanticIdx.MarkReady()
		logger.Info("Semantic backfill complete (%d pages indexed); index_ready=true", len(stats.PagesToIndex))
	})
	if enqueueErr != nil {
		logger.Warn("Failed to enqueue semantic backfill jobs: %v", enqueueErr)
	}
}
