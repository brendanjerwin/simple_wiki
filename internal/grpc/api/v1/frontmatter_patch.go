package v1

import (
	"context"
	"math"
	"os"
	"reflect"
	"strconv"
	"strings"

	apiv1 "github.com/brendanjerwin/simple_wiki/gen/go/api/v1"
	"github.com/brendanjerwin/simple_wiki/wikipage"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
)

const errKeyNotFoundInPathFmt = "key %q not found in path %q"

type patchSegmentKind int

const (
	patchSegmentKey patchSegmentKind = iota
	patchSegmentIndex
	patchSegmentInlineMatch
	patchSegmentStructMatch
)

type patchOpKind int

const (
	patchOpValue patchOpKind = iota + 1
	patchOpMerge
	patchOpAppend
	patchOpRemove
	patchOpIncrement
)

const floatBitSize = 64

type patchPathSegment struct {
	kind        patchSegmentKind
	key         string
	index       int
	matchKey    string
	matchValue  string
	matchQuoted bool
	matchStruct map[string]any
}

type compiledFrontmatterPatch struct {
	rawPath   string
	segments  []patchPathSegment
	op        patchOpKind
	value     any
	merge     map[string]any
	increment float64
	hasMin    bool
	minVal    float64
	hasMax    bool
	maxVal    float64
	matchAll  bool
	upsert    bool
}

// PatchFrontmatter implements the PatchFrontmatter RPC.
func (s *Server) PatchFrontmatter(ctx context.Context, req *apiv1.PatchFrontmatterRequest) (*apiv1.PatchFrontmatterResponse, error) {
	if req.GetPage() == "" {
		return nil, status.Error(codes.InvalidArgument, pageNameRequiredErr)
	}

	compiled, err := compilePatchRequest(req)
	if err != nil {
		return nil, err
	}

	pageID := wikipage.PageIdentifier(req.GetPage())
	if err := s.validatePatchPageAccess(ctx, pageID); err != nil {
		return nil, err
	}

	updatedFm, err := s.executeCompiledPatches(ctx, req.GetPage(), req.GetExpectedVersionHash(), compiled)
	if err != nil {
		return nil, err
	}

	filteredFm := filterIdentifierKey(updatedFm)
	updatedFmStruct, err := structpb.NewStruct(filteredFm)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to convert patched frontmatter to struct: %v", err)
	}

	return &apiv1.PatchFrontmatterResponse{
		Frontmatter: updatedFmStruct,
		VersionHash: computeFrontmatterHash(updatedFm),
	}, nil
}

func compilePatchRequest(req *apiv1.PatchFrontmatterRequest) ([]compiledFrontmatterPatch, error) {
	rawPatches, err := normalizePatchRequest(req)
	if err != nil {
		return nil, err
	}
	compiled := make([]compiledFrontmatterPatch, 0, len(rawPatches))
	for _, rawPatch := range rawPatches {
		patch, compileErr := compileFrontmatterPatch(rawPatch)
		if compileErr != nil {
			return nil, compileErr
		}
		compiled = append(compiled, patch)
	}
	return compiled, nil
}

func (s *Server) validatePatchPageAccess(ctx context.Context, pageID wikipage.PageIdentifier) error {
	if guardErr := requireUserMutable(s.pageReaderMutator, pageID); guardErr != nil {
		return guardErr
	}
	if authErr := requireAuthorized(ctx, s.pageReaderMutator, pageID); authErr != nil {
		return authErr
	}
	// Precondition check: fail with NotFound on a missing page rather than
	// creating a new page inside ModifyFrontMatterAndMarkdown.
	if _, _, readErr := s.pageReaderMutator.ReadFrontMatter(pageID); readErr != nil {
		if os.IsNotExist(readErr) {
			return status.Errorf(codes.NotFound, pageNotFoundErrFmt, string(pageID))
		}
		return status.Errorf(codes.Internal, failedToReadFrontmatterErrFmt, readErr)
	}
	return nil
}

func (s *Server) executeCompiledPatches(
	ctx context.Context,
	page, expectedHash string,
	compiled []compiledFrontmatterPatch,
) (map[string]any, error) {
	var (
		updatedFm map[string]any
		patchErr  error
	)
	modifyErr := s.modifyFrontmatter(ctx, page, func(current wikipage.FrontMatter) (wikipage.FrontMatter, error) {
		if err := verifyFrontmatterVersionHash(page, current, expectedHash); err != nil {
			patchErr = err
			return nil, err
		}
		cloned := cloneFrontmatterMap(current)
		if err := applyCompiledPatchList(cloned, compiled); err != nil {
			patchErr = err
			return nil, err
		}
		updatedFm = cloned
		return wikipage.FrontMatter(cloned), nil
	})
	if patchErr != nil {
		return nil, patchErr
	}
	if modifyErr != nil {
		return nil, status.Errorf(codes.Internal, failedToWriteFrontmatterErrFmt, modifyErr)
	}
	return updatedFm, nil
}

func verifyFrontmatterVersionHash(page string, current wikipage.FrontMatter, expectedHash string) error {
	if expectedHash == "" {
		return nil
	}
	currentHash := computeFrontmatterHash(current)
	if currentHash != expectedHash {
		return status.Errorf(codes.Aborted, "frontmatter version mismatch on %q: expected %s, got %s; refetch and retry", page, expectedHash, currentHash)
	}
	return nil
}

func applyCompiledPatchList(root map[string]any, compiled []compiledFrontmatterPatch) error {
	for _, patch := range compiled {
		if err := applyCompiledPatch(root, patch); err != nil {
			return err
		}
	}
	return nil
}

func normalizePatchRequest(req *apiv1.PatchFrontmatterRequest) ([]*apiv1.FrontmatterPatch, error) {
	hasShorthand := req.GetPath() != "" || req.GetMatch() != nil || req.GetValue() != nil ||
		req.GetMerge() != nil || req.GetField() != "" || req.GetMatchAll() ||
		req.GetAppend() != nil || req.GetRemove() || req.Increment != nil ||
		req.Min != nil || req.Max != nil || req.GetUpsert()
	hasBatch := len(req.GetPatches()) > 0

	if hasShorthand && hasBatch {
		return nil, status.Error(codes.InvalidArgument, "cannot combine shorthand patch fields with patches list")
	}
	if !hasShorthand && !hasBatch {
		return nil, status.Error(codes.InvalidArgument, "at least one patch (path or patches) is required")
	}
	if hasBatch {
		return req.GetPatches(), nil
	}
	return []*apiv1.FrontmatterPatch{{
		Path:      req.GetPath(),
		Match:     req.GetMatch(),
		Value:     req.GetValue(),
		Merge:     req.GetMerge(),
		Field:     req.GetField(),
		MatchAll:  req.GetMatchAll(),
		Append:    req.GetAppend(),
		Remove:    req.GetRemove(),
		Increment: req.Increment,
		Min:       req.Min,
		Max:       req.Max,
		Upsert:    req.GetUpsert(),
	}}, nil
}

func compileFrontmatterPatch(raw *apiv1.FrontmatterPatch) (compiledFrontmatterPatch, error) {
	if raw == nil {
		return compiledFrontmatterPatch{}, status.Error(codes.InvalidArgument, "patch entry cannot be nil")
	}

	segments, err := parsePatchPath(raw.GetPath())
	if err != nil {
		return compiledFrontmatterPatch{}, err
	}
	if err := validateTopLevelPatchSegment(segments); err != nil {
		return compiledFrontmatterPatch{}, err
	}

	op, err := extractPatchOperation(raw)
	if err != nil {
		return compiledFrontmatterPatch{}, err
	}
	if err := validateIncrementBounds(raw, op); err != nil {
		return compiledFrontmatterPatch{}, err
	}

	segments, err = appendMatchAndFieldSegments(segments, raw)
	if err != nil {
		return compiledFrontmatterPatch{}, err
	}
	if err := validateUpsertPatch(raw, op, segments); err != nil {
		return compiledFrontmatterPatch{}, err
	}

	compiled := compiledFrontmatterPatch{
		rawPath:  raw.GetPath(),
		segments: segments,
		op:       op,
		matchAll: raw.GetMatchAll(),
		upsert:   raw.GetUpsert(),
	}
	populatePatchOpPayload(&compiled, raw)
	return compiled, nil
}

func extractPatchOperation(raw *apiv1.FrontmatterPatch) (patchOpKind, error) {
	var (
		op    patchOpKind
		count int
	)
	if raw.GetValue() != nil {
		op = patchOpValue
		count++
	}
	if raw.GetMerge() != nil {
		op = patchOpMerge
		count++
	}
	if raw.GetAppend() != nil {
		op = patchOpAppend
		count++
	}
	if raw.GetRemove() {
		op = patchOpRemove
		count++
	}
	if raw.Increment != nil {
		op = patchOpIncrement
		count++
	}
	if count > 1 {
		return 0, status.Error(codes.InvalidArgument, "patch operations (value, merge, append, remove, increment) are mutually exclusive")
	}
	if count == 0 {
		return 0, status.Error(codes.InvalidArgument, "one of value, merge, append, remove, or increment must be specified")
	}
	return op, nil
}

func validateIncrementBounds(raw *apiv1.FrontmatterPatch, op patchOpKind) error {
	if (raw.Min != nil || raw.Max != nil) && op != patchOpIncrement {
		return status.Error(codes.InvalidArgument, "min and max require increment to be specified")
	}
	if op != patchOpIncrement {
		return nil
	}
	if !isFiniteFloat(raw.GetIncrement()) {
		return status.Error(codes.InvalidArgument, "increment must be a finite number")
	}
	if raw.Min != nil && !isFiniteFloat(raw.GetMin()) {
		return status.Error(codes.InvalidArgument, "min must be a finite number")
	}
	if raw.Max != nil && !isFiniteFloat(raw.GetMax()) {
		return status.Error(codes.InvalidArgument, "max must be a finite number")
	}
	if raw.Min != nil && raw.Max != nil && raw.GetMin() > raw.GetMax() {
		return status.Error(codes.InvalidArgument, "min cannot be greater than max")
	}
	return nil
}

func isFiniteFloat(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func appendMatchAndFieldSegments(segments []patchPathSegment, raw *apiv1.FrontmatterPatch) ([]patchPathSegment, error) {
	if raw.GetField() != "" && raw.GetMatch() == nil {
		return nil, status.Error(codes.InvalidArgument, "field requires match to be specified")
	}
	if raw.GetMatch() == nil {
		return segments, nil
	}
	matchMap := raw.GetMatch().AsMap()
	if len(matchMap) == 0 {
		return nil, status.Error(codes.InvalidArgument, "match struct cannot be empty")
	}
	segments = append(segments, patchPathSegment{
		kind:        patchSegmentStructMatch,
		matchStruct: matchMap,
	})
	if raw.GetField() != "" {
		fieldSegments, fieldErr := parsePatchPath(raw.GetField())
		if fieldErr != nil {
			return nil, status.Errorf(codes.InvalidArgument, "invalid field path %q: %s", raw.GetField(), status.Convert(fieldErr).Message())
		}
		segments = append(segments, fieldSegments...)
	}
	return segments, nil
}

func validateUpsertPatch(raw *apiv1.FrontmatterPatch, op patchOpKind, segments []patchPathSegment) error {
	if !raw.GetUpsert() {
		return nil
	}
	if op == patchOpRemove {
		return status.Error(codes.InvalidArgument, "upsert cannot be combined with remove")
	}
	for _, seg := range segments {
		if seg.kind == patchSegmentInlineMatch || seg.kind == patchSegmentStructMatch {
			return nil
		}
	}
	return status.Error(codes.InvalidArgument, "upsert requires a match selector")
}

func populatePatchOpPayload(compiled *compiledFrontmatterPatch, raw *apiv1.FrontmatterPatch) {
	switch compiled.op {
	case patchOpValue:
		compiled.value = raw.GetValue().AsInterface()
	case patchOpMerge:
		compiled.merge = raw.GetMerge().AsMap()
	case patchOpAppend:
		compiled.value = raw.GetAppend().AsInterface()
	case patchOpIncrement:
		compiled.increment = raw.GetIncrement()
		if raw.Min != nil {
			compiled.hasMin = true
			compiled.minVal = raw.GetMin()
		}
		if raw.Max != nil {
			compiled.hasMax = true
			compiled.maxVal = raw.GetMax()
		}
	case patchOpRemove:
		// No payload required for remove.
	default:
		// Unreachable: extractPatchOperation validates all known operations.
	}
}

func validateTopLevelPatchSegment(segments []patchPathSegment) error {
	if len(segments) == 0 || segments[0].kind != patchSegmentKey {
		return status.Error(codes.InvalidArgument, "patch path must start with a top-level key")
	}
	topKey := segments[0].key
	if topKey == identifierKey {
		return status.Error(codes.InvalidArgument, "identifier key cannot be modified")
	}
	if wikipage.IsReservedTopLevelKey(topKey) {
		return reservedNamespaceError(topKey)
	}
	return nil
}

func parsePatchPath(raw string) ([]patchPathSegment, error) {
	if raw == "" {
		return nil, status.Error(codes.InvalidArgument, "patch path cannot be empty")
	}

	var segments []patchPathSegment
	pos := 0
	for pos < len(raw) {
		var (
			seg     patchPathSegment
			nextPos int
			err     error
		)
		switch raw[pos] {
		case '.':
			return nil, status.Errorf(codes.InvalidArgument, "unexpected '.' at position %d in path %q", pos, raw)
		case ']':
			return nil, status.Errorf(codes.InvalidArgument, "unexpected ']' at position %d in path %q", pos, raw)
		case '[':
			seg, nextPos, err = parseBracketSegment(raw, pos)
			if err != nil {
				return nil, err
			}
			nextPos, err = advanceAfterBracket(raw, nextPos)
		default:
			seg, nextPos, err = parseKeyPathSegment(raw, pos)
		}
		if err != nil {
			return nil, err
		}
		segments = append(segments, seg)
		pos = nextPos
	}
	return segments, nil
}

func parseKeyPathSegment(raw string, pos int) (patchPathSegment, int, error) {
	key, nextPos := readKeySegment(raw, pos)
	if key == "" {
		return patchPathSegment{}, 0, status.Errorf(codes.InvalidArgument, "empty key segment at position %d in path %q", pos, raw)
	}
	nextPos, err := advanceOptionalDot(raw, nextPos)
	if err != nil {
		return patchPathSegment{}, 0, err
	}
	return patchPathSegment{kind: patchSegmentKey, key: key}, nextPos, nil
}

func advanceAfterBracket(raw string, pos int) (int, error) {
	if pos >= len(raw) || raw[pos] == '[' {
		return pos, nil
	}
	if raw[pos] == '.' {
		return advanceOptionalDot(raw, pos)
	}
	return 0, status.Errorf(codes.InvalidArgument, "expected '.' or '[' after ']' at position %d in path %q", pos, raw)
}

func advanceOptionalDot(raw string, pos int) (int, error) {
	if pos >= len(raw) || raw[pos] != '.' {
		return pos, nil
	}
	pos++
	if pos == len(raw) {
		return 0, status.Errorf(codes.InvalidArgument, "trailing '.' in path %q", raw)
	}
	return pos, nil
}

func readKeySegment(raw string, start int) (string, int) {
	pos := start
	for pos < len(raw) && raw[pos] != '.' && raw[pos] != '[' && raw[pos] != ']' {
		pos++
	}
	return raw[start:pos], pos
}

func parseBracketSegment(raw string, start int) (patchPathSegment, int, error) {
	closePos, err := findClosingBracket(raw, start)
	if err != nil {
		return patchPathSegment{}, 0, err
	}
	inner := raw[start+1 : closePos]
	if inner == "" {
		return patchPathSegment{}, 0, status.Errorf(codes.InvalidArgument, "empty bracket selector in path %q", raw)
	}

	if eqPos := strings.IndexByte(inner, '='); eqPos >= 0 {
		matchKey := strings.TrimSpace(inner[:eqPos])
		rawVal := strings.TrimSpace(inner[eqPos+1:])
		if matchKey == "" || rawVal == "" {
			return patchPathSegment{}, 0, status.Errorf(codes.InvalidArgument, "malformed selector [%s] in path %q", inner, raw)
		}
		matchVal, quoted, unquoteErr := unquoteSelectorValue(rawVal)
		if unquoteErr != nil {
			return patchPathSegment{}, 0, status.Errorf(codes.InvalidArgument, "invalid quoted value in selector [%s]: %s", inner, status.Convert(unquoteErr).Message())
		}
		return patchPathSegment{
			kind:        patchSegmentInlineMatch,
			matchKey:    matchKey,
			matchValue:  matchVal,
			matchQuoted: quoted,
		}, closePos + 1, nil
	}

	idx, convErr := strconv.Atoi(strings.TrimSpace(inner))
	if convErr != nil || idx < 0 {
		return patchPathSegment{}, 0, status.Errorf(codes.InvalidArgument, "invalid array index [%s] in path %q", inner, raw)
	}
	return patchPathSegment{
		kind:  patchSegmentIndex,
		index: idx,
	}, closePos + 1, nil
}

func findClosingBracket(raw string, openPos int) (int, error) {
	for i := openPos + 1; i < len(raw); i++ {
		ch := raw[i]
		if ch == '"' || ch == '\'' {
			i = skipQuotedLiteral(raw, i)
			continue
		}
		if ch == ']' {
			return i, nil
		}
	}
	return 0, status.Errorf(codes.InvalidArgument, "unclosed '[' at position %d in path %q", openPos, raw)
}

func skipQuotedLiteral(raw string, quotePos int) int {
	quote := raw[quotePos]
	for i := quotePos + 1; i < len(raw); i++ {
		if raw[i] == '\\' {
			i++
			continue
		}
		if raw[i] == quote {
			return i
		}
	}
	return len(raw) - 1
}

func unquoteSelectorValue(rawVal string) (string, bool, error) {
	if rawVal[0] != '"' && rawVal[0] != '\'' {
		return rawVal, false, nil
	}
	quote := rawVal[0]
	if len(rawVal) < 2 || rawVal[len(rawVal)-1] != quote {
		return "", false, status.Error(codes.InvalidArgument, "mismatched or unterminated quote in selector value")
	}
	unescaped, err := unescapeQuotedSelector(rawVal[1:len(rawVal)-1], quote)
	if err != nil {
		return "", false, err
	}
	return unescaped, true, nil
}

func unescapeQuotedSelector(inner string, quote byte) (string, error) {
	var out strings.Builder
	for i := 0; i < len(inner); i++ {
		ch := inner[i]
		if ch == '\\' {
			if i+1 >= len(inner) {
				return "", status.Error(codes.InvalidArgument, "trailing escape inside quoted selector value")
			}
			i++
			out.WriteByte(inner[i])
			continue
		}
		if ch == quote {
			return "", status.Error(codes.InvalidArgument, "unescaped quote inside selector value")
		}
		out.WriteByte(ch)
	}
	return out.String(), nil
}

func applyCompiledPatch(root map[string]any, patch compiledFrontmatterPatch) error {
	_, err := applyPatchAt(root, patch.segments, patch)
	return err
}

func applyPatchAt(node any, segments []patchPathSegment, patch compiledFrontmatterPatch) (any, error) {
	if len(segments) == 0 {
		return applyLeafMutation(node, patch)
	}

	seg := segments[0]
	rest := segments[1:]
	switch seg.kind {
	case patchSegmentKey:
		return applyKeySegment(node, seg, rest, patch)
	case patchSegmentIndex:
		return applyIndexSegment(node, seg, rest, patch)
	case patchSegmentInlineMatch, patchSegmentStructMatch:
		return applyMatchSegment(node, seg, rest, patch)
	default:
		return nil, status.Error(codes.Internal, "unknown patch path segment kind")
	}
}

func applyLeafMutation(target any, patch compiledFrontmatterPatch) (any, error) {
	switch patch.op {
	case patchOpValue:
		return cloneFrontmatterValue(patch.value), nil
	case patchOpMerge:
		targetMap, ok := target.(map[string]any)
		if !ok {
			return nil, status.Errorf(codes.InvalidArgument, "merge requires a map target at path %q", patch.rawPath)
		}
		mergeFrontmatterDeep(targetMap, cloneFrontmatterMap(patch.merge))
		return targetMap, nil
	case patchOpAppend:
		slice, ok := asAnySlice(target)
		if !ok {
			return nil, status.Errorf(codes.InvalidArgument, "append requires an array target at path %q", patch.rawPath)
		}
		return append(slice, cloneFrontmatterValue(patch.value)), nil
	case patchOpIncrement:
		current, ok := asFloat64(target)
		if !ok {
			return nil, status.Errorf(codes.InvalidArgument, "increment requires a numeric target at path %q", patch.rawPath)
		}
		return applyIncrementValue(current, patch), nil
	default:
		return nil, status.Error(codes.Internal, "unsupported leaf mutation operation")
	}
}

func applyIncrementValue(current float64, patch compiledFrontmatterPatch) float64 {
	next := current + patch.increment
	if patch.hasMin && next < patch.minVal {
		next = patch.minVal
	}
	if patch.hasMax && next > patch.maxVal {
		next = patch.maxVal
	}
	return next
}

func applyKeySegment(node any, seg patchPathSegment, rest []patchPathSegment, patch compiledFrontmatterPatch) (any, error) {
	m, ok := node.(map[string]any)
	if !ok {
		return nil, status.Errorf(codes.InvalidArgument, "cannot traverse key %q on non-map value in path %q", seg.key, patch.rawPath)
	}

	if len(rest) == 0 {
		return applyLeafKeySegment(m, seg.key, patch)
	}

	child, exists := m[seg.key]
	if !exists {
		created, err := createMissingIntermediateChild(seg.key, rest[0].kind, patch)
		if err != nil {
			return nil, err
		}
		child = created
		m[seg.key] = child
	}

	updated, err := applyPatchAt(child, rest, patch)
	if err != nil {
		return nil, err
	}
	m[seg.key] = updated
	return m, nil
}

func applyLeafKeySegment(m map[string]any, key string, patch compiledFrontmatterPatch) (map[string]any, error) {
	if patch.op == patchOpRemove {
		if _, exists := m[key]; !exists {
			return nil, status.Errorf(codes.NotFound, errKeyNotFoundInPathFmt, key, patch.rawPath)
		}
		delete(m, key)
		return m, nil
	}
	if patch.op == patchOpValue {
		m[key] = cloneFrontmatterValue(patch.value)
		return m, nil
	}

	existing, exists := m[key]
	if !exists {
		existing = defaultMissingLeafValue(patch.op)
	}
	updated, err := applyLeafMutation(existing, patch)
	if err != nil {
		return nil, err
	}
	m[key] = updated
	return m, nil
}

func defaultMissingLeafValue(op patchOpKind) any {
	switch op {
	case patchOpMerge:
		return make(map[string]any)
	case patchOpAppend:
		return []any{}
	case patchOpIncrement:
		return float64(0)
	default:
		return nil
	}
}

func createMissingIntermediateChild(key string, nextKind patchSegmentKind, patch compiledFrontmatterPatch) (any, error) {
	if patch.op == patchOpRemove {
		return nil, status.Errorf(codes.NotFound, errKeyNotFoundInPathFmt, key, patch.rawPath)
	}
	if nextKind == patchSegmentKey {
		return make(map[string]any), nil
	}
	if patch.upsert && (nextKind == patchSegmentInlineMatch || nextKind == patchSegmentStructMatch) {
		return []any{}, nil
	}
	return nil, status.Errorf(codes.NotFound, errKeyNotFoundInPathFmt, key, patch.rawPath)
}

func applyIndexSegment(node any, seg patchPathSegment, rest []patchPathSegment, patch compiledFrontmatterPatch) (any, error) {
	slice, ok := asAnySlice(node)
	if !ok {
		return nil, status.Errorf(codes.InvalidArgument, "cannot index non-array value at [%d] in path %q", seg.index, patch.rawPath)
	}
	if seg.index < 0 || seg.index >= len(slice) {
		return nil, status.Errorf(codes.OutOfRange, "index %d is out of range for array of length %d in path %q", seg.index, len(slice), patch.rawPath)
	}
	if len(rest) == 0 && patch.op == patchOpRemove {
		copy(slice[seg.index:], slice[seg.index+1:])
		slice[len(slice)-1] = nil
		return slice[:len(slice)-1], nil
	}
	updated, err := applyPatchAt(slice[seg.index], rest, patch)
	if err != nil {
		return nil, err
	}
	slice[seg.index] = updated
	return slice, nil
}

func applyMatchSegment(node any, seg patchPathSegment, rest []patchPathSegment, patch compiledFrontmatterPatch) (any, error) {
	slice, ok := asAnySlice(node)
	if !ok {
		return nil, status.Errorf(codes.InvalidArgument, "cannot apply array selector to non-array value in path %q", patch.rawPath)
	}

	if len(rest) == 0 && patch.op == patchOpRemove {
		return removeMatchedElements(slice, seg, patch)
	}

	matched := 0
	for i, elem := range slice {
		elemMap, isMap := elem.(map[string]any)
		if !isMap || !elementMatchesSegment(elemMap, seg) {
			continue
		}
		updated, err := applyPatchAt(elemMap, rest, patch)
		if err != nil {
			return nil, err
		}
		slice[i] = updated
		matched++
		if !patch.matchAll {
			break
		}
	}

	if matched == 0 {
		if patch.upsert {
			return appendUpsertElement(slice, seg, rest, patch)
		}
		return nil, status.Errorf(codes.NotFound, "no matching element found at path %q", patch.rawPath)
	}
	return slice, nil
}

func removeMatchedElements(slice []any, seg patchPathSegment, patch compiledFrontmatterPatch) ([]any, error) {
	removed := 0
	out := make([]any, 0, len(slice))
	for _, elem := range slice {
		elemMap, isMap := elem.(map[string]any)
		if isMap && elementMatchesSegment(elemMap, seg) && (patch.matchAll || removed == 0) {
			removed++
			continue
		}
		out = append(out, elem)
	}
	if removed == 0 {
		return nil, status.Errorf(codes.NotFound, "no matching element found at path %q", patch.rawPath)
	}
	return out, nil
}

func appendUpsertElement(slice []any, seg patchPathSegment, rest []patchPathSegment, patch compiledFrontmatterPatch) ([]any, error) {
	if len(rest) == 0 && patch.op == patchOpValue {
		return append(slice, cloneFrontmatterValue(patch.value)), nil
	}
	seed := seedMapFromMatchSegment(seg)
	updated, err := applyPatchAt(seed, rest, patch)
	if err != nil {
		return nil, err
	}
	return append(slice, updated), nil
}

func parseStrictBool(raw string) (parsed, ok bool) {
	switch raw {
	case "true":
		return true, true
	case "false":
		return false, true
	default:
		return false, false
	}
}

func seedMapFromMatchSegment(seg patchPathSegment) map[string]any {
	if seg.kind == patchSegmentStructMatch {
		return cloneFrontmatterMap(seg.matchStruct)
	}
	val := any(seg.matchValue)
	if !seg.matchQuoted {
		if b, ok := parseStrictBool(seg.matchValue); ok {
			val = b
		} else if num, err := strconv.ParseFloat(seg.matchValue, floatBitSize); err == nil && isFiniteFloat(num) {
			val = num
		}
	}
	return map[string]any{seg.matchKey: val}
}

func elementMatchesSegment(elem map[string]any, seg patchPathSegment) bool {
	if seg.kind == patchSegmentInlineMatch {
		actual, exists := elem[seg.matchKey]
		if !exists {
			return false
		}
		return frontmatterMatchesInlineValue(actual, seg.matchValue, seg.matchQuoted)
	}
	for k, expected := range seg.matchStruct {
		actual, exists := elem[k]
		if !exists || !frontmatterValuesEqual(actual, expected) {
			return false
		}
	}
	return true
}

//revive:disable-next-line:flag-parameter -- quoted distinguishes string-only matching from numeric/bool unquoted literals
func frontmatterMatchesInlineValue(actual any, expected string, quoted bool) bool {
	if str, ok := actual.(string); ok {
		return str == expected
	}
	if quoted {
		return false
	}
	if b, ok := actual.(bool); ok {
		parsed, okBool := parseStrictBool(expected)
		return okBool && b == parsed
	}
	if num, ok := asFloat64(actual); ok {
		parsed, err := strconv.ParseFloat(expected, floatBitSize)
		return err == nil && isFiniteFloat(parsed) && num == parsed
	}
	return false
}

func frontmatterValuesEqual(a, b any) bool {
	if a == nil && b == nil {
		return true
	}
	if aNum, okA := asFloat64(a); okA {
		if bNum, okB := asFloat64(b); okB {
			return aNum == bNum
		}
		return false
	}
	return reflect.DeepEqual(a, b)
}

func asFloat64(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case int32:
		return float64(n), true
	case uint64:
		return float64(n), true
	case uint:
		return float64(n), true
	default:
		return 0, false
	}
}

func asAnySlice(node any) ([]any, bool) {
	switch s := node.(type) {
	case []any:
		return s, true
	case []map[string]any:
		out := make([]any, len(s))
		for i, m := range s {
			out[i] = m
		}
		return out, true
	default:
		return nil, false
	}
}

func cloneFrontmatterMap(src map[string]any) map[string]any {
	if src == nil {
		return make(map[string]any)
	}
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = cloneFrontmatterValue(v)
	}
	return out
}

func cloneFrontmatterValue(v any) any {
	switch typed := v.(type) {
	case map[string]any:
		return cloneFrontmatterMap(typed)
	case []any:
		out := make([]any, len(typed))
		for i, elem := range typed {
			out[i] = cloneFrontmatterValue(elem)
		}
		return out
	case []map[string]any:
		out := make([]any, len(typed))
		for i, elem := range typed {
			out[i] = cloneFrontmatterMap(elem)
		}
		return out
	default:
		return v
	}
}
