package v1

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/tailscale"
	"github.com/brendanjerwin/simple_wiki/wikipage"
	"github.com/pelletier/go-toml/v2"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
)

// pageExistingAtomicModifier supports atomic read-modify-write of an existing
// page without creating missing pages or performing a separate pre-read.
type pageExistingAtomicModifier interface {
	ModifyExistingFrontMatterAndMarkdown(identifier wikipage.PageIdentifier, modifier func(wikipage.FrontMatter, wikipage.Markdown) (wikipage.FrontMatter, wikipage.Markdown, error), identity wikipage.Identity) error
}

// computeFrontmatterHash returns a canonical sha256 hash over user-visible
// frontmatter using the same TOML serialization as disk persistence (excluding
// identifier and reserved top-level namespaces so wiki.page_app_state writes
// never invalidate frontmatter OCC handles, and nil keys match TOML round-trips).
func computeFrontmatterHash(fm map[string]any) string {
	return computeFilteredFrontmatterHash(filterIdentifierKey(fm))
}

// computeFilteredFrontmatterHash hashes an already-filtered user-visible
// frontmatter map without allocating a second filtered copy.
func computeFilteredFrontmatterHash(filtered map[string]any) string {
	if len(filtered) == 0 {
		filtered = map[string]any{}
	}
	encoded, err := toml.Marshal(filtered)
	if err != nil {
		encoded = fmt.Appendf(nil, "%v", filtered)
	}
	sum := sha256.Sum256(encoded)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// filterIdentifierKey returns a copy of fm with the identifier key and
// every reserved top-level key removed. Reserved subtrees are owned by
// dedicated services (see reserved.go); letting a generic editor read
// them would invite a round-trip through Merge/Replace that the registry
// would reject. Hiding them at read time keeps the edit dialog working
// without special-casing.
func filterIdentifierKey(fm map[string]any) map[string]any {
	if fm == nil {
		return nil
	}

	filtered := make(map[string]any, len(fm))
	for k, v := range fm {
		if k == identifierKey || wikipage.IsReservedTopLevelKey(k) {
			continue
		}
		filtered[k] = v
	}
	return filtered
}

// validateNoIdentifierKey checks if the frontmatter contains an identifier key.
func validateNoIdentifierKey(fm map[string]any) error {
	if fm == nil {
		return nil
	}

	if _, exists := fm[identifierKey]; exists {
		return status.Error(codes.InvalidArgument, "identifier key cannot be modified")
	}
	return nil
}

func mergeFrontmatterDeep(target, source map[string]any) {
	for key, value := range source {
		nestedSource, ok := value.(map[string]any)
		if !ok {
			target[key] = value
			continue
		}

		existingValue := target[key]
		nestedTarget, ok := existingValue.(map[string]any)
		if !ok {
			nestedTarget = make(map[string]any)
			target[key] = nestedTarget
		}

		mergeFrontmatterDeep(nestedTarget, nestedSource)
	}
}

// isIdentifierKeyPath checks if the given path targets the identifier key at the root level.
func isIdentifierKeyPath(path []*apiv1.PathComponent) bool {
	if len(path) != 1 {
		return false
	}

	keyComp, ok := path[0].Component.(*apiv1.PathComponent_Key)
	if !ok {
		return false
	}

	return keyComp.Key == identifierKey
}

// removeAtPath recursively traverses the data structure according to the path
// and removes the element at the end of the path. It returns the modified data
// structure. For slices, this may be a new slice instance.
func removeAtPath(data any, path []*apiv1.PathComponent) (any, error) {
	if len(path) == 0 {
		// This should be caught by the public-facing method, but as a safeguard:
		return nil, status.Error(codes.InvalidArgument, "path cannot be empty")
	}

	component := path[0]
	remainingPath := path[1:]

	switch v := data.(type) {
	case map[string]any:
		return removeAtPathFromMap(v, component, remainingPath)
	case []any:
		return removeAtPathFromSlice(v, component, remainingPath)
	default:
		// Trying to traverse deeper, but `data` is a primitive.
		return nil, status.Error(codes.InvalidArgument, "path is deeper than data structure")
	}
}

// removeAtPathFromMap handles the map case for removeAtPath.
func removeAtPathFromMap(v map[string]any, component *apiv1.PathComponent, remainingPath []*apiv1.PathComponent) (any, error) {
	keyComp, ok := component.Component.(*apiv1.PathComponent_Key)
	if !ok {
		return nil, status.Errorf(codes.InvalidArgument, "path component is not a key for a map: %T", component.Component)
	}
	key := keyComp.Key

	value, exists := v[key]
	if !exists {
		return nil, status.Errorf(codes.NotFound, "key '%s' not found", key)
	}

	if len(remainingPath) == 0 {
		// Base case: remove key from map
		delete(v, key)
		return v, nil
	}

	// Recursive step
	newValue, err := removeAtPath(value, remainingPath)
	if err != nil {
		return nil, err
	}
	v[key] = newValue
	return v, nil
}

// removeAtPathFromSlice handles the slice case for removeAtPath.
func removeAtPathFromSlice(v []any, component *apiv1.PathComponent, remainingPath []*apiv1.PathComponent) (any, error) {
	indexComp, ok := component.Component.(*apiv1.PathComponent_Index)
	if !ok {
		return nil, status.Errorf(codes.InvalidArgument, "path component is not an index for a slice: %T", component.Component)
	}
	idx := int(indexComp.Index)

	if idx < 0 || idx >= len(v) {
		return nil, status.Errorf(codes.OutOfRange, "index %d is out of range for slice of length %d", idx, len(v))
	}

	if len(remainingPath) == 0 {
		// Base case: remove item from slice, zeroing the vacated slot to prevent memory leaks.
		copy(v[idx:], v[idx+1:])
		v[len(v)-1] = nil
		return v[:len(v)-1], nil
	}

	// Recursive step
	newValue, err := removeAtPath(v[idx], remainingPath)
	if err != nil {
		return nil, err
	}
	v[idx] = newValue
	return v, nil
}

// GetFrontmatter implements the GetFrontmatter RPC.
func (s *Server) GetFrontmatter(ctx context.Context, req *apiv1.GetFrontmatterRequest) (resp *apiv1.GetFrontmatterResponse, err error) {
	pageID := wikipage.PageIdentifier(req.Page)
	var fm map[string]any
	_, fm, err = s.pageReaderMutator.ReadFrontMatter(pageID)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, status.Errorf(codes.NotFound, pageNotFoundErrFmt, req.Page)
		}
		return nil, status.Errorf(codes.Internal, failedToReadFrontmatterErrFmt, err)
	}
	if authErr := checkAuthorized(ctx, pageID, fm); authErr != nil {
		return nil, authErr
	}

	// Filter out the identifier key from the response
	filteredFm := filterIdentifierKey(fm)

	var structFm *structpb.Struct
	structFm, err = structpb.NewStruct(filteredFm)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to convert frontmatter to struct: %v", err)
	}

	return &apiv1.GetFrontmatterResponse{
		Frontmatter: structFm,
		VersionHash: computeFilteredFrontmatterHash(filteredFm),
	}, nil
}

// modifyFrontmatter runs mutate against the page's current frontmatter inside
// the page store's per-page lock, enforcing system-page and authorization guards
// in-lock and passing the markdown through untouched.
//
// The lock spans the read as well as the write, so the map that is written
// back is always the map the mutation was applied to. Reading the frontmatter,
// mutating it in memory, and then calling WriteFrontMatter leaves a window in
// which any other writer's change to the page is silently discarded — the
// lost-update class behind issue #1404 (appended checklist items vanishing
// with no tombstone).
//
// runFrontmatterMutation wraps guard + mutate execution inside a storage
// callback and normalizes callback, read, and write error codes.
func (s *Server) runFrontmatterMutation(
	ctx context.Context,
	page string,
	mutate func(wikipage.FrontMatter) (wikipage.FrontMatter, error),
	exec func(wikipage.PageIdentifier, func(wikipage.FrontMatter, wikipage.Markdown) (wikipage.FrontMatter, wikipage.Markdown, error), wikipage.Identity) error,
	mapReadErr func(error) error,
) error {
	pageID := wikipage.PageIdentifier(page)
	var (
		callbackInvoked bool
		callbackErr     error
	)
	err := exec(pageID, func(fm wikipage.FrontMatter, md wikipage.Markdown) (wikipage.FrontMatter, wikipage.Markdown, error) {
		callbackInvoked = true
		if guardErr := checkUserMutableAndAuthorized(ctx, pageID, fm); guardErr != nil {
			callbackErr = guardErr
			return nil, "", guardErr
		}
		next, mutateErr := mutate(fm)
		if mutateErr != nil {
			callbackErr = mutateErr
			return nil, "", mutateErr
		}
		return next, md, nil
	}, tailscale.IdentityFromContext(ctx))
	if callbackErr != nil {
		return callbackErr
	}
	if err != nil {
		if !callbackInvoked {
			return mapReadErr(err)
		}
		return status.Errorf(codes.Internal, failedToWriteFrontmatterErrFmt, err)
	}
	s.notifyPageDataChangedIfStoreSilent(pageID)
	return nil
}

// Guard or mutate errors are returned directly with their gRPC status codes;
// storage write errors are wrapped as codes.Internal.
func (s *Server) modifyFrontmatter(ctx context.Context, page string, mutate func(wikipage.FrontMatter) (wikipage.FrontMatter, error)) error {
	atomicMod, amErr := requirePageAtomicModifier(s.pageReaderMutator)
	if amErr != nil {
		return amErr
	}
	return s.runFrontmatterMutation(ctx, page, mutate, atomicMod.ModifyFrontMatterAndMarkdown, func(err error) error {
		return status.Errorf(codes.Internal, failedToReadFrontmatterErrFmt, err)
	})
}

// modifyExistingFrontmatter runs mutate against an existing page's frontmatter
// inside the per-page lock without creating missing pages or performing
// redundant pre-reads when the backing store implements pageExistingAtomicModifier.
func (s *Server) modifyExistingFrontmatter(ctx context.Context, page string, mutate func(wikipage.FrontMatter) (wikipage.FrontMatter, error)) error {
	if existingMod, ok := s.pageReaderMutator.(pageExistingAtomicModifier); ok {
		return s.runFrontmatterMutation(ctx, page, mutate, existingMod.ModifyExistingFrontMatterAndMarkdown, func(err error) error {
			if os.IsNotExist(err) {
				return status.Errorf(codes.NotFound, pageNotFoundErrFmt, page)
			}
			return status.Errorf(codes.Internal, failedToReadFrontmatterErrFmt, err)
		})
	}

	// Fallback for stores/mocks that only implement ModifyFrontMatterAndMarkdown:
	// verify existence once so missing pages fail with NotFound instead of creating a page.
	pageID := wikipage.PageIdentifier(page)
	_, existingFM, readErr := s.pageReaderMutator.ReadFrontMatter(pageID)
	if readErr != nil {
		if os.IsNotExist(readErr) {
			return status.Errorf(codes.NotFound, pageNotFoundErrFmt, page)
		}
		return status.Errorf(codes.Internal, failedToReadFrontmatterErrFmt, readErr)
	}
	if guardErr := checkUserMutableAndAuthorized(ctx, pageID, existingFM); guardErr != nil {
		return guardErr
	}
	return s.modifyFrontmatter(ctx, page, mutate)
}

// MergeFrontmatter implements the MergeFrontmatter RPC.
func (s *Server) MergeFrontmatter(ctx context.Context, req *apiv1.MergeFrontmatterRequest) (resp *apiv1.MergeFrontmatterResponse, err error) {
	// Validate that the request doesn't contain an identifier key or any
	// reserved top-level namespace.
	if req.Frontmatter != nil {
		newFm := req.Frontmatter.AsMap()
		if err := validateNoIdentifierKey(newFm); err != nil {
			return nil, err
		}
		if reserved := reservedKeyInMap(newFm); reserved != "" {
			return nil, reservedNamespaceError(reserved)
		}
	}

	var mergedFm map[string]any
	err = s.modifyFrontmatter(ctx, req.Page, func(current wikipage.FrontMatter) (wikipage.FrontMatter, error) {
		mergedFm = map[string]any(current)
		if mergedFm == nil {
			mergedFm = make(map[string]any)
		}
		if req.Frontmatter != nil {
			mergeFrontmatterDeep(mergedFm, req.Frontmatter.AsMap())
		}
		return wikipage.FrontMatter(mergedFm), nil
	})
	if err != nil {
		return nil, err
	}

	// Filter out the identifier key from the response
	filteredFm := filterIdentifierKey(mergedFm)
	mergedFmStruct, err := structpb.NewStruct(filteredFm)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to convert merged frontmatter to struct: %v", err)
	}

	return &apiv1.MergeFrontmatterResponse{
		Frontmatter: mergedFmStruct,
	}, nil
}

// ReplaceFrontmatter implements the ReplaceFrontmatter RPC.
func (s *Server) ReplaceFrontmatter(ctx context.Context, req *apiv1.ReplaceFrontmatterRequest) (resp *apiv1.ReplaceFrontmatterResponse, err error) {
	var fm map[string]any
	if req.Frontmatter != nil {
		fm = req.Frontmatter.AsMap()
		if reserved := reservedKeyInMap(fm); reserved != "" {
			return nil, reservedNamespaceError(reserved)
		}
		// Filter out any user-provided identifier key and set the correct one
		fm = filterIdentifierKey(fm)
		fm[identifierKey] = req.Page
	}

	err = s.modifyFrontmatter(ctx, req.Page, func(current wikipage.FrontMatter) (wikipage.FrontMatter, error) {
		if fm == nil {
			return nil, nil
		}
		// Carry every reserved subtree forward — a caller unaware of those
		// namespaces must not be able to destroy them via Replace.
		preserveReservedSubtrees(current, fm)
		return wikipage.FrontMatter(fm), nil
	})
	if err != nil {
		return nil, err
	}

	// Return the frontmatter without the identifier key
	var responseFm map[string]any
	if fm != nil {
		responseFm = filterIdentifierKey(fm)
	}

	var responseFmStruct *structpb.Struct
	if len(responseFm) > 0 {
		responseFmStruct, err = structpb.NewStruct(responseFm)
		if err != nil {
			return nil, status.Errorf(codes.Internal, "failed to convert frontmatter to struct: %v", err)
		}
	}

	return &apiv1.ReplaceFrontmatterResponse{
		Frontmatter: responseFmStruct,
	}, nil
}

// RemoveKeyAtPath implements the RemoveKeyAtPath RPC.
func (s *Server) RemoveKeyAtPath(ctx context.Context, req *apiv1.RemoveKeyAtPathRequest) (*apiv1.RemoveKeyAtPathResponse, error) {
	if len(req.GetKeyPath()) == 0 {
		return nil, status.Error(codes.InvalidArgument, "key_path cannot be empty")
	}

	// Validate that the path is not targeting the identifier key
	if isIdentifierKeyPath(req.GetKeyPath()) {
		return nil, status.Error(codes.InvalidArgument, "identifier key cannot be removed")
	}

	// Reject any path under a reserved top-level namespace.
	if reserved := reservedKeyOnPath(req.GetKeyPath()); reserved != "" {
		return nil, reservedNamespaceError(reserved)
	}

	var updatedFm map[string]any
	err := s.modifyExistingFrontmatter(ctx, req.Page, func(current wikipage.FrontMatter) (wikipage.FrontMatter, error) {
		base := map[string]any(current)
		if base == nil {
			// Attempting to remove from a non-existent frontmatter. The path will not be found.
			base = make(map[string]any)
		}

		updated, removeErr := removeAtPath(base, req.GetKeyPath())
		if removeErr != nil {
			return nil, removeErr
		}
		asMap, ok := updated.(map[string]any)
		if !ok {
			return nil, status.Error(codes.Internal, "remove key at path produced a non-map frontmatter")
		}
		updatedFm = asMap
		return wikipage.FrontMatter(updatedFm), nil
	})
	if err != nil {
		return nil, err
	}

	// Filter out the identifier key from the response
	filteredFm := filterIdentifierKey(updatedFm)
	updatedFmStruct, err := structpb.NewStruct(filteredFm)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to convert updated frontmatter to struct: %v", err)
	}

	return &apiv1.RemoveKeyAtPathResponse{
		Frontmatter: updatedFmStruct,
	}, nil
}
