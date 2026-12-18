package api

import (
	"encoding/base64"
	"errors"
	"net/http"
	"sort"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/kube"
	"github.com/syst-m/cmux-manager-web/internal/store"
)

// config.go — api.md §7, the namespace config surface: the two ConfigMaps the sessions read their
// config out of, the write endpoints that change them, and the history/diff pair that records every
// change.
//
// The reads are implemented against the cache: `ade-agent-env` and `ade-agent-files` are the two
// ConfigMaps api.md §7.1 names, and both are in the informer set, so the env values and the file
// blobs are cache reads rather than API calls. The write side is not: a PUT has to validate, patch
// through kube.PatchConfigMap, append a store revision, and answer with the §7.3 per-file semantics —
// four coordinated steps that M3 owns as one body, and which is why the two PUT routes answer 501
// here while the two GET routes do not.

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
	values := make(map[string]any, len(cm.Data))
	for k, v := range cm.Data {
		values[k] = v
	}
	body := dto.ConfigEnvResponse{
		ConfigMap:       cm.Name,
		ResourceVersion: cm.ResourceVersion,
		Values:          values,
	}
	_ = writeDTO(w, req, http.StatusOK, body)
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
	names := make([]string, 0, len(cm.Data))
	for name := range cm.Data {
		names = append(names, name)
	}
	sort.Strings(names)

	out := dto.ConfigFilesResponse{ConfigMap: cm.Name}
	for _, name := range names {
		out.Files = append(out.Files, dto.ConfigFile{
			Name:    name,
			Content: base64.StdEncoding.EncodeToString([]byte(cm.Data[name])),
			Size:    int64(len(cm.Data[name])),
			Mount:   configFileMounts[name],
		})
	}
	_ = writeDTO(w, req, http.StatusOK, out)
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

// handleConfigEnvKey is PUT /api/v1/config/env/{key} (api.md §7.3, admin): set one key in
// ade-agent-env. The body is four steps — validate the key, patch the ConfigMap through
// kube.ConfigMapDataPatch, append a store revision, answer with dto.ConfigWriteResult — and M3 owns
// them as one unit; a partial version of it (patch without revision) is how a config history silently
// stops being complete.
func (r *Router) handleConfigEnvKey(w http.ResponseWriter, req *http.Request) { notImplemented(w, req) }

// handleConfigFile is PUT /api/v1/config/files/{name} (api.md §7.3, admin): write one file blob, with
// the §7.3 restartRequired / persistsAcrossReplacement answer that differs per file.
func (r *Router) handleConfigFile(w http.ResponseWriter, req *http.Request) { notImplemented(w, req) }
