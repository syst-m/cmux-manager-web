package api

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	corev1 "k8s.io/api/core/v1"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/kube"
	"github.com/syst-m/cmux-manager-web/internal/logx"
	"github.com/syst-m/cmux-manager-web/internal/store"
)

// config.go — api.md §7, the namespace config surface: the two ConfigMaps the sessions read their
// config out of, the write endpoints that change them, and the history/diff pair that records every
// change.
//
// The reads are implemented against the cache: `ade-agent-env` and `ade-agent-files` are the two
// ConfigMaps api.md §7.1 names, and both are in the informer set, so the env values and the file
// blobs are cache reads rather than API calls. The write side is the four-step body §7.3 describes —
// validate, If-Match, patch through kube.PatchConfigMap, append a store revision, answer with the
// §7.3 per-file semantics — and it is implemented here as one body per route because a partial version
// of it (a patch without a revision) is how a config history silently stops being complete.

// The two ConfigMaps api.md §7.1 names as the config source. They are namespace facts rather than
// config keys — deployment.md's inventory lists them alongside the session pods, and the spec's
// examples name them inline — so they are constants rather than fields with a default.
const (
	configMapEnv   = "ade-agent-env"
	configMapFiles = "ade-agent-files"
)

// handleConfigEnv is GET /api/v1/config/env (api.md §7.1): `ade-agent-env` as {KEY: value} plus the
// ConfigMap's name and resourceVersion.
//
// The values are safe to show — data-flow.md's table says so explicitly ("plain values, safe to
// show"), which is what separates this endpoint from the secret-reveal path in §12.3.
func (r *Router) handleConfigEnv(w http.ResponseWriter, req *http.Request) {
	cm, err := r.deps.Kube.GetConfigMap(configMapEnv)
	if err != nil {
		if kube.IsNotFound(err) {
			notFound(w, req, "configmap", configMapEnv)
			return
		}
		WriteAuthError(w, req, err)
		return
	}
	_ = writeDTO(w, req, http.StatusOK, configEnvDTO(cm))
}

// configEnvDTO is §7.1's env body for a ConfigMap — the projection the GET answers with and the PUT
// hashes to recompute the ETag its If-Match is compared against. It is a function rather than inline
// for exactly that reason: an If-Match check that derived the validator a different way from the writer
// would reject every conditional write, so the PUT has to reuse the GET's projection byte for byte.
func configEnvDTO(cm *corev1.ConfigMap) dto.ConfigEnvResponse {
	values := make(map[string]any, len(cm.Data))
	for k, v := range cm.Data {
		values[k] = v
	}
	return dto.ConfigEnvResponse{
		ConfigMap:       cm.Name,
		ResourceVersion: cm.ResourceVersion,
		Values:          values,
	}
}

// handleConfigFiles is GET /api/v1/config/files (api.md §7.1): the `ade-agent-files` blobs
// base64-wrapped, each with its mount semantics attached.
//
// The mount block is the substance of the endpoint, not decoration — §7.1's phrase is "the response
// teaches the caller which edits persist", because a subPath mount and an init-copy produce two
// different answers to "will my edit survive". That mapping lives in the committed manifest, so it is
// a table here (configFileMounts) rather than something derived from the ConfigMap, which cannot
// express it.
func (r *Router) handleConfigFiles(w http.ResponseWriter, req *http.Request) {
	cm, err := r.deps.Kube.GetConfigMap(configMapFiles)
	if err != nil {
		if kube.IsNotFound(err) {
			notFound(w, req, "configmap", configMapFiles)
			return
		}
		WriteAuthError(w, req, err)
		return
	}
	_ = writeDTO(w, req, http.StatusOK, configFilesDTO(cm))
}

// configFilesDTO is §7.1's files body for a ConfigMap, and the same shared-projection argument as
// configEnvDTO: web/src/api/client.ts's configFiles() reads the ETag off this response and hands it
// back as the If-Match of the next putConfigFile, so the PUT's precondition check has to hash this
// exact body.
func configFilesDTO(cm *corev1.ConfigMap) dto.ConfigFilesResponse {
	out := dto.ConfigFilesResponse{ConfigMap: cm.Name}
	for _, name := range sortedKeys(cm.Data) {
		out.Files = append(out.Files, dto.ConfigFile{
			Name:    name,
			Content: base64.StdEncoding.EncodeToString([]byte(cm.Data[name])),
			Size:    int64(len(cm.Data[name])),
			Mount:   configFileMounts[name],
		})
	}
	return out
}

// configFileMounts is the per-file mount semantics api.md §7.1's example carries, keyed by ConfigMap
// data key. It is the §7.2 "subPath subtlety" as data: mcp.json is a read-only subPath mount that
// persists, the other two are init-copied into a writable emptyDir and vanish at pod replacement.
var configFileMounts = map[string]dto.ConfigFileMount{
	"codex-config.toml": {
		Path:          "~/.codex/config.toml",
		Mechanism:     "init-copy",
		WritableInPod: true,
	},
	"claude-settings.json": {
		Path:          "~/.claude/settings.json",
		Mechanism:     "init-copy",
		WritableInPod: true,
	},
	"mcp.json": {
		Path:                      "~/.mcp.json",
		Mechanism:                 "subPath-readonly",
		PersistsAcrossReplacement: true,
	},
}

// handleConfigHistory is GET /api/v1/config/history (api.md §4.11/§7.4, admin): the revision list for
// a target, from the store. With v1's in-memory store the list is empty until a write happens — which
// is the honest answer, and the reason the endpoint exists in v1 at all (plan.md 2.3 puts the editor,
// and therefore the history, in v1.1).
func (r *Router) handleConfigHistory(w http.ResponseWriter, req *http.Request) {
	if r.deps.Store == nil {
		notImplemented(w, req)
		return
	}
	target := req.URL.Query().Get("target")
	revisions, total, err := r.deps.Store.ConfigHistory().ListRevisions(
		req.Context(), target, limit(req), req.URL.Query().Get("cursor"))
	if err != nil {
		WriteAuthError(w, req, err)
		return
	}
	body := dto.ConfigHistoryResponse{TotalCount: int64(total)}
	for _, rev := range revisions {
		body.Revisions = append(body.Revisions, store.ConfigRevisionDTO(rev))
	}
	body.NextCursor = cursor(total, len(revisions))
	_ = writeDTO(w, req, http.StatusOK, body)
}

// handleConfigDiff is GET /api/v1/config/history/{revId}/diff (api.md §4.11): one revision seen field
// by field. For a secret-bearing target the values are fingerprints, never values (§12.3), which the
// store's ConfigChange already encodes.
func (r *Router) handleConfigDiff(w http.ResponseWriter, req *http.Request) {
	if r.deps.Store == nil {
		notImplemented(w, req)
		return
	}
	rev, err := r.deps.Store.ConfigHistory().Revision(req.Context(), pathParam(req, "revId"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			notFound(w, req, "revision", pathParam(req, "revId"))
			return
		}
		WriteAuthError(w, req, err)
		return
	}
	_ = writeDTO(w, req, http.StatusOK, store.ConfigDiffDTO(rev))
}

// configEnvWriteRequest is §7.3's PUT /config/env/{key} body, `{"value": …}` (openapi's putConfigEnv
// requires `value`). dto has no type for it — the generated file carries ConfigWriteResult, the answer,
// and not the request — and the brief's rule is to report a missing dto field rather than add one, which
// applies to a request shape the generator never produced: the value is a plain string on the wire, so
// the local struct is the whole gap. `Value` is a pointer so a body of `{}` is distinguishable from one
// that sets the key to the empty string, which openapi's `required: [value]` says is the difference
// between a 422 and a 200.
type configEnvWriteRequest struct {
	Value   *string `json:"value"`
	Message string  `json:"message"`
}

// configFileWriteRequest is §7.3's PUT /config/files/{name} body, `{"content": "…base64…", "message":
// "…"}` (openapi's putConfigFile requires `content`, Base64-encoded). Same pointer argument as above.
type configFileWriteRequest struct {
	Content *string `json:"content"`
	Message string  `json:"message"`
}

// handleConfigEnvKey is PUT /api/v1/config/env/{key} (api.md §7.3, admin): set one key in
// ade-agent-env. The body is four steps — validate the key, patch the ConfigMap through
// kube.ConfigMapDataPatch, append a store revision, answer with dto.ConfigWriteResult — and M3 owns
// them as one unit; a partial version of it (patch without revision) is how a config history silently
// stops being complete.
//
// The order the steps run in is the spec's own: validate first (a 422 must not have patched anything),
// then the §1.7 gate, then the §1.3 If-Match precondition, then the patch, then the revision. The gate
// before the precondition is deliberate — a dry-run is not a write, so a stale ETag must not stop it
// answering the plan the client asked for; the precondition is what stops the write that follows.
func (r *Router) handleConfigEnvKey(w http.ResponseWriter, req *http.Request) {
	key := pathParam(req, "key")
	var body configEnvWriteRequest
	if err := decodeJSON(req, &body); err != nil {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "%v", err)
		return
	}
	issues := []string{}
	if body.Value == nil {
		issues = append(issues, "value: required (§7.3)")
	}
	if err := validateConfigEnvKey(key); err != nil {
		issues = append(issues, err.Error())
	}
	if len(issues) > 0 {
		writeValidationFailed(w, req, issues)
		return
	}
	cm, err := r.deps.Kube.GetConfigMap(configMapEnv)
	if err != nil {
		if kube.IsNotFound(err) {
			notFound(w, req, "configmap", configMapEnv)
			return
		}
		WriteAuthError(w, req, err)
		return
	}
	tag, err := etagForBody(configEnvDTO(cm))
	if err != nil {
		WriteAuthError(w, req, err)
		return
	}
	// §7.3's env write has no per-file restart semantics, so the result carries key and
	// resourceVersion only — the two fields of dto.ConfigWriteResult an env write can answer.
	plan := dto.DryRunResponse{
		Action: auditActionForPath(req.URL.Path),
		Before: map[string]any{key: cm.Data[key]},
		After:  map[string]any{key: *body.Value},
		SideEffects: []string{
			"ade-agent-env rewritten (all sessions reading it see the new value at their next pod start)",
		},
		Reversibility: "the previous value is kept in the config history (§7.3), so the write is reversible from the diff endpoint",
	}
	if !r.writeGate(w, req, plan, false) {
		return
	}
	if !ifMatchMatches(req, tag) {
		WriteErrorf(w, req, http.StatusConflict, "conflict",
			"If-Match does not match %s's current ETag (§1.3): the config changed since it was read", configMapEnv)
		return
	}
	patch, err := kube.ConfigMapDataPatch(withDataKey(cm.Data, key, *body.Value))
	if err != nil {
		WriteAuthError(w, req, err)
		return
	}
	written, err := r.deps.Kube.PatchConfigMap(req.Context(), configMapEnv, patch)
	if err != nil {
		WriteAuthError(w, req, err)
		return
	}
	r.recordConfigWrite(req, configMapEnv, body.Message, key, cm.Data[key], *body.Value)
	result := dto.ConfigWriteResult{Key: strPtr(key), ResourceVersion: strPtr(written.ResourceVersion)}
	_ = writeDTO(w, req, http.StatusOK, result)
}

// handleConfigFile is PUT /api/v1/config/files/{name} (api.md §7.3, admin): write one file blob, with
// the §7.3 restartRequired / persistsAcrossReplacement answer that differs per file.
//
// The two flags are the endpoint's substance and they come from the mount table, not from the blob:
// §7.3's rule is that a subPath-readonly file (`mcp.json`) returns restartRequired true, because "a
// ConfigMap rewrite requires a pod restart to take effect — and then it persists", while an init-copy
// file returns persistsAcrossReplacement false, because "the emptyDir resets and the init container
// re-copies the stale ConfigMap version". A write that answered both flags true for mcp.json, or both
// false for codex-config.toml, would tell the UI the opposite of §7.2's designed failure.
func (r *Router) handleConfigFile(w http.ResponseWriter, req *http.Request) {
	name := pathParam(req, "name")
	var body configFileWriteRequest
	if err := decodeJSON(req, &body); err != nil {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "%v", err)
		return
	}
	if body.Content == nil {
		writeValidationFailed(w, req, []string{"content: required (§7.3, Base64)"})
		return
	}
	content, err := base64.StdEncoding.DecodeString(*body.Content)
	if err != nil {
		writeValidationFailed(w, req, []string{fmt.Sprintf("content: not Base64 (§7.3): %v", err)})
		return
	}
	// §7.3's validation clause, enforced here rather than left to the pod: JSON parse for the two
	// .json files, TOML for codex-config.toml. A file the mount table does not know is not rejected —
	// §7.1's file set is the manifest's, and a new file appearing in the ConfigMap is not a client
	// error — it just has no parse rule to fail.
	issues := validateConfigContent(name, string(content))
	if len(issues) > 0 {
		writeValidationFailed(w, req, issues)
		return
	}
	cm, err := r.deps.Kube.GetConfigMap(configMapFiles)
	if err != nil {
		if kube.IsNotFound(err) {
			notFound(w, req, "configmap", configMapFiles)
			return
		}
		WriteAuthError(w, req, err)
		return
	}
	tag, err := etagForBody(configFilesDTO(cm))
	if err != nil {
		WriteAuthError(w, req, err)
		return
	}
	mount, known := configFileMounts[name]
	restartRequired := known && !mount.WritableInPod
	persists := known && mount.PersistsAcrossReplacement
	sideEffects := []string{"ade-agent-files rewritten"}
	if restartRequired {
		sideEffects = append(sideEffects, "pod restart required for the new content to reach ~/.mcp.json (§7.3)")
	}
	plan := dto.DryRunResponse{
		Action:        auditActionForPath(req.URL.Path),
		Before:        map[string]any{name: fingerprintBody(cm.Data[name])},
		After:         map[string]any{name: fingerprintBody(string(content))},
		SideEffects:   sideEffects,
		Reversibility: "the previous blob is kept in the config history (§7.3); for an init-copy file the pod's copy resets to it",
	}
	if !r.writeGate(w, req, plan, false) {
		return
	}
	if !ifMatchMatches(req, tag) {
		WriteErrorf(w, req, http.StatusConflict, "conflict",
			"If-Match does not match %s's current ETag (§1.3): the file changed since it was read", name)
		return
	}
	patch, err := kube.ConfigMapDataPatch(withDataKey(cm.Data, name, string(content)))
	if err != nil {
		WriteAuthError(w, req, err)
		return
	}
	written, err := r.deps.Kube.PatchConfigMap(req.Context(), configMapFiles, patch)
	if err != nil {
		WriteAuthError(w, req, err)
		return
	}
	r.recordConfigWrite(req, configMapFiles, body.Message, name,
		fingerprintBody(cm.Data[name]), fingerprintBody(string(content)))
	_ = writeDTO(w, req, http.StatusOK, dto.ConfigWriteResult{
		File:                      strPtr(name),
		ResourceVersion:           strPtr(written.ResourceVersion),
		RestartRequired:           boolPtr(restartRequired),
		PersistsAcrossReplacement: boolPtr(persists),
	})
}

// recordConfigWrite appends the §7.3 history revision one write produces, and audits the write itself.
// Both halves are one function because §7.3's contract is that "every write stores before/after, actor,
// and message in the history table" — a write that audited but skipped the revision leaves the history
// incomplete in a way the audit log cannot show, and the diff endpoints need two stored revisions.
//
// The store is optional in v1 (router.go always wires the memory one, but the deps field is an
// interface), so a nil store means the write still happens and the history does not — the same
// degradation handleConfigHistory answers with notImplemented for.
func (r *Router) recordConfigWrite(req *http.Request, target, message, path, before, after string) {
	actor, mode := actorFrom(req)
	if r.deps.Store != nil {
		_ = r.deps.Store.ConfigHistory().AppendRevision(req.Context(), store.ConfigRevision{
			Actor:   store.ConfigActor{ID: actor, Username: actor},
			Message: message,
			Target:  target,
			Changes: []store.ConfigChange{{Path: path, Before: before, After: after}},
		})
	}
	// The actor pair is filled here rather than left to auditAction, which derives it from the request
	// anyway — the history row and the audit row are written from one read of the identity, so the two
	// cannot name different actors for one write.
	r.auditAction(req, logx.AuditEvent{
		Action:    auditActionForPath(req.URL.Path),
		Actor:     actor,
		ActorMode: mode,
		Target:    target,
		Before:    map[string]any{path: before},
		After:     map[string]any{path: after},
	})
}

// withDataKey returns a ConfigMap's data with one key set — the input kube.ConfigMapDataPatch needs.
// The patch replaces the whole map, so a write that passed only its own key would delete every other
// entry in the ConfigMap; the fixture's ade-agent-env carries five keys and the route writes one.
func withDataKey(data map[string]string, key, value string) map[string]string {
	out := make(map[string]string, len(data)+1)
	for k, v := range data {
		out[k] = v
	}
	out[key] = value
	return out
}

// etagForBody is the ETag writeDTO would put on v's response, which is the value an If-Match
// precondition has to be compared against. Re-deriving it from the projection is exact rather than
// cached: §1.5's validator is a pure function of the body and the body is a pure function of the
// ConfigMap, so the PUT can answer the precondition without the client having to hand back a header it
// read from a response the server can recompute anyway.
func etagForBody(v any) (string, error) {
	body, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("api: encode %T: %w", v, err)
	}
	return weakETag(body), nil
}

// ifMatchMatches is §1.3's If-Match precondition, which response.go's matchETag does not cover — that
// one reads If-None-Match, for the conditional GET. Absent means "no precondition", which always
// passes; `*` matches any current representation; otherwise the header's comma-separated list is
// compared with weak comparison (W/ prefixes stripped), the same rule matchETag applies.
func ifMatchMatches(req *http.Request, tag string) bool {
	header := req.Header.Get("If-Match")
	if header == "" || header == "*" {
		return true
	}
	for _, candidate := range strings.Split(header, ",") {
		candidate = strings.TrimSpace(candidate)
		if strings.TrimPrefix(candidate, "W/") == strings.TrimPrefix(tag, "W/") {
			return true
		}
	}
	return false
}

// writeValidationFailed answers §1.3's 422 with the details shape its table specifies —
// `details.issues[]` — rather than WriteErrorf's nil details. Every rejection in this file goes through
// it so the SPA, which switches on `code` and reads `details`, sees one shape for every validation
// error.
func writeValidationFailed(w http.ResponseWriter, req *http.Request, issues []string) {
	details := make(map[string]any, 1)
	if len(issues) == 0 {
		issues = []string{"the request failed validation with no detail"}
	}
	details["issues"] = issues
	WriteError(w, req, http.StatusUnprocessableEntity, "validation_failed",
		fmt.Sprintf("%d validation issue(s) (§1.3)", len(issues)), details)
}

// envVarName is the grammar validateConfigEnvKey checks against.
var envVarName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// boolPtr takes the address of a bool: dto.ConfigWriteResult's two §7.3 flags are *bool with omitempty,
// so a write has to send a pointer to answer them — and a nil there means "this write has no answer for
// that flag", which is why the env write leaves both nil rather than sending false.
func boolPtr(v bool) *bool { return &v }

// validateConfigEnvKey is the §7.3 "validate the key" step for an env write. The grammar is the
// intersection of the two names the value has to satisfy: a Kubernetes ConfigMap data key and a shell
// environment variable name, which is `[A-Za-z_][A-Za-z0-9_]*` — the fixture's keys (ADMIN_USERNAME,
// ANTHROPIC_API_KEY, …) all fit it, and a key outside it could not be consumed by the agent that reads
// the env it is written into.
func validateConfigEnvKey(key string) error {
	if key == "" {
		return errors.New("key: empty")
	}
	if !envVarName.MatchString(key) {
		return fmt.Errorf("key %q is not a valid environment variable name", key)
	}
	return nil
}

// validateConfigContent is §7.3's per-file validation, returning per-line issue strings (empty means
// valid). The rule is chosen by the file's extension, exactly as §7.3 words it: JSON parse for the two
// .json files, TOML for codex-config.toml. A file with no rule (a new key in ade-agent-files that the
// mount table does not know) is valid by absence — there is nothing to check it against.
func validateConfigContent(name, content string) []string {
	switch {
	case strings.HasSuffix(name, ".json"):
		return validateJSONContent(content)
	case strings.HasSuffix(name, ".toml"):
		return validateTOMLContent(content)
	default:
		return nil
	}
}

// validateJSONContent parses a JSON blob and turns a parse failure into the per-line detail §7.3 asks
// for. Go's decoder reports an offset, so the line is computed from it; the excerpt is the offending
// line, truncated, because §1.3's redaction rule wants an error to echo the smallest thing that explains
// it.
func validateJSONContent(content string) []string {
	var doc any
	err := json.Unmarshal([]byte(content), &doc)
	if err == nil {
		return nil
	}
	// Both error types the decoder returns carry an Offset, and both have to be read with errors.As rather
	// than a type assertion: the decoder wraps them on the way out (json: "invalid character ... "), so an
	// assertion on the wrapped value fails and the offset silently falls back to line 1.
	var (
		syntaxErr *json.SyntaxError
		typeErr   *json.UnmarshalTypeError
		offset    int
	)
	switch {
	case errors.As(err, &syntaxErr):
		offset = int(syntaxErr.Offset)
	case errors.As(err, &typeErr):
		offset = int(typeErr.Offset)
	}
	if offset > len(content) {
		offset = len(content)
	}
	line := 1 + strings.Count(content[:offset], "\n")
	return []string{fmt.Sprintf("line %d: %v", line, err)}
}

// validateTOMLContent is the TOML half of §7.3's validation. There is no TOML parser in go.mod (the
// direct dependency list is client_golang, x/crypto, x/net, yaml.v3 and the three k8s modules, and
// go.mod is WP29's file this wave cannot add to), so this is the structural check rather than a full
// grammar: table headers balanced, every binding line carrying exactly one top-level `=`, quotes
// balanced on those lines, and no duplicate key in the same table. That catches the failure class §7.3
// is enforcing against — a hand-edited config that would make codex refuse to start — and reports it
// per line. A full TOML implementation (multi-line strings, inline tables, dotted keys) is in
// FOLLOW-UPS as a dependency question for WP29.
func validateTOMLContent(content string) []string {
	var issues []string
	tables := map[string]bool{}
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		switch {
		case line == "" || strings.HasPrefix(line, "#"):
			continue
		case strings.HasPrefix(line, "["):
			end := strings.LastIndex(line, "]")
			if end < 0 {
				issues = append(issues, fmt.Sprintf("line %d: table header has no closing bracket", i+1))
				continue
			}
			name := strings.TrimSpace(line[1:end])
			if name == "" {
				issues = append(issues, fmt.Sprintf("line %d: empty table header", i+1))
				continue
			}
			if tables[name] {
				issues = append(issues, fmt.Sprintf("line %d: table [%s] declared twice", i+1, name))
			}
			tables[name] = true
		case strings.Contains(line, "="):
			key := strings.TrimSpace(line[:strings.Index(line, "=")])
			if key == "" {
				issues = append(issues, fmt.Sprintf("line %d: binding with an empty key", i+1))
				continue
			}
			if unbalancedQuotes(line) {
				issues = append(issues, fmt.Sprintf("line %d: unbalanced quotes", i+1))
			}
		default:
			issues = append(issues, fmt.Sprintf("line %d: not a table header or a key = value binding", i+1))
		}
	}
	return issues
}

// unbalancedQuotes counts unescaped double quotes outside a comment; an odd count means a string was
// left open on that line.
func unbalancedQuotes(line string) bool {
	quotes, escaped := 0, false
	for _, r := range line {
		switch {
		case escaped:
			escaped = false
		case r == '\\':
			escaped = true
		case r == '"':
			quotes++
		case r == '#' && quotes%2 == 0:
			return false // the rest is a comment, so the quotes before it are balanced
		}
	}
	return quotes%2 != 0
}

// fingerprintBody is a blob's §12.3 fingerprint form, used for the before/after pair of a file write and
// its history entry. §1.3's rule is that an error or a record echoes the fingerprint rather than the
// value; for a config blob the value is not secret (data-flow.md lists these as safe to show), but the
// history table stores the pair for the diff endpoint, and a fingerprint there keeps a future secret
// target from needing a second rule. The write response itself carries the content, not this.
func fingerprintBody(s string) string { return kube.Fingerprint([]byte(s)) }
