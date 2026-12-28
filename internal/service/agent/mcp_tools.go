package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"mime"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"app/internal/contracts"
	domainagent "app/internal/domain/agent"
	domainbinaries "app/internal/domain/binaries"
	domainprefs "app/internal/domain/preferences"
	"app/internal/engine"
	"app/internal/fsutil"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	// Tool output stays in the model's context for the rest of the conversation, so results are capped.
	maxWorkspaceReadBytes = 64 << 10 // ~16k tokens of text
	maxImageReadBytes     = 5 << 20
	maxListEntries        = 300
)

type runNodeToolInput struct {
	Type      string         `json:"type" jsonschema:"Node type from workflow_list_specs"`
	Input     map[string]any `json:"input" jsonschema:"Input ports and params by name; media ports take file/folder paths or lists; omitted params use UI defaults"`
	Recursive bool           `json:"recursive,omitempty" jsonschema:"Include sub-folders"`
}

// graphNodeToolInput mirrors engine.GraphNode with params as an object: GraphNode.Params is a
// json.RawMessage, which the MCP schema generator types as "null or array" and so rejects every object.
type graphNodeToolInput struct {
	ID     string         `json:"id"`
	Type   string         `json:"type"`
	Params map[string]any `json:"params,omitempty" jsonschema:"Same input keys as workflow_run_node"`
}

type runGraphToolInput struct {
	Nodes     []graphNodeToolInput `json:"nodes" jsonschema:"Graph nodes (same input keys as workflow_run_node)"`
	Edges     []engine.Edge        `json:"edges,omitempty"`
	Recursive bool                 `json:"recursive,omitempty" jsonschema:"Include sub-folders"`
}

func (in runGraphToolInput) graphNodes() []engine.GraphNode {
	out := make([]engine.GraphNode, 0, len(in.Nodes))
	for _, n := range in.Nodes {
		var raw json.RawMessage
		if len(n.Params) > 0 {
			raw, _ = json.Marshal(n.Params) // a map[string]any decoded from JSON always re-encodes
		}
		out = append(out, engine.GraphNode{ID: n.ID, Type: n.Type, Params: raw})
	}
	return out
}

type binaryIDToolInput struct {
	ID string `json:"id" jsonschema:"Binary id, e.g. ffmpeg"`
}

type preferencesUpdateToolInput struct {
	Theme    string `json:"theme,omitempty" jsonschema:"system|light|dark"`
	Language string `json:"language,omitempty" jsonschema:"en|vi"`
}

type listFilesToolInput struct {
	Dir        string `json:"dir,omitempty" jsonschema:"Absolute folder path; default: agent workspace"`
	Recursive  bool   `json:"recursive,omitempty" jsonschema:"Include files in subfolders"`
	MaxEntries int    `json:"max_entries,omitempty" jsonschema:"Maximum entries to return (default 300, max 1000)"`
}

type readFileToolInput struct {
	Path      string `json:"path" jsonschema:"Text, image, video or audio file path"`
	StartLine int    `json:"start_line,omitempty" jsonschema:"1-based starting line for large files (enables chunked reading past 64 KiB)"`
	EndLine   int    `json:"end_line,omitempty" jsonschema:"1-based inclusive ending line (optional)"`
}

type writeFileToolInput struct {
	Path    string `json:"path" jsonschema:"Text file path (.txt .md .json .srt .vtt .csv .xml); relative = agent workspace"`
	Content string `json:"content"`
}

type editFileToolInput struct {
	Path       string `json:"path" jsonschema:"Text file path; relative = agent workspace"`
	Mode       string `json:"mode,omitempty" jsonschema:"replace (default) or append"`
	Content    string `json:"content" jsonschema:"Replacement text or text to append"`
	OldText    string `json:"old_text,omitempty" jsonschema:"Exact text block to replace (when mode=replace)"`
	ReplaceAll bool   `json:"replace_all,omitempty" jsonschema:"Replace every occurrence of old_text"`
	StartLine  int    `json:"start_line,omitempty" jsonschema:"1-based starting line to replace if old_text is omitted"`
	EndLine    int    `json:"end_line,omitempty" jsonschema:"1-based inclusive ending line to replace"`
}

type searchTextToolInput struct {
	Dir           string `json:"dir,omitempty" jsonschema:"Folder to search; default: agent workspace"`
	Query         string `json:"query" jsonschema:"Text query to search across readable text files"`
	CaseSensitive bool   `json:"case_sensitive,omitempty" jsonschema:"Case-sensitive search (default false)"`
	MaxResults    int    `json:"max_results,omitempty" jsonschema:"Max matching lines (default 50, max 200)"`
}

type readDocumentToolInput struct {
	Path        string `json:"path" jsonschema:"Document path (.docx, .odt, .rtf, .pdf)"`
	OffsetChars int    `json:"offset_chars,omitempty" jsonschema:"0-based character offset to start reading"`
	LimitChars  int    `json:"limit_chars,omitempty" jsonschema:"Max characters per chunk (default 32000, max 100000)"`
}

type moveFileToolInput struct {
	Source      string `json:"source"`
	Destination string `json:"destination" jsonschema:"File path or folder; extension must not change"`
	Overwrite   bool   `json:"overwrite,omitempty" jsonschema:"Replace an existing file (needs approval)"`
}

// scrubSecretParams removes the values of a node's secret settings (engine.Param.Secret, e.g. an API key
// the user pasted) from the stored chat history once the node ran: the app keeps them in the credential
// store only.
func (s *Service) scrubSecretParams(ctx context.Context, spec engine.Spec, input map[string]any) {
	for _, p := range spec.Params {
		if !p.Secret {
			continue
		}
		if v, _ := input[p.Name].(string); len(strings.TrimSpace(v)) >= minScrubbedSecret {
			if err := s.repo.RedactChatMessages(ctx, strings.TrimSpace(v), "[secret saved]"); err != nil {
				s.log.WarnContext(ctx, "agent: scrub secret from chat history", "error", err)
			}
		}
	}
}

// minScrubbedSecret avoids rewriting history for trivially short values that are not real keys.
const minScrubbedSecret = 8

type deleteFileToolInput struct {
	Path string `json:"path" jsonschema:"File to delete"`
}

type skillReadToolInput struct {
	Name     string `json:"name" jsonschema:"Skill slug listed in <skills>, or \"shared\" to read a shared SSOT contract"`
	Resource string `json:"resource,omitempty" jsonschema:"Optional companion file inside the skill directory (or filename in shared/); defaults to SKILL.md"`
}

type inspectAssetToolInput struct {
	AssetID string `json:"asset_id" jsonschema:"Media asset ID to inspect"`
}

type mediaListToolInput struct {
	Kind   string `json:"kind,omitempty" jsonschema:"Optional asset kind filter: image|video|audio"`
	Search string `json:"search,omitempty" jsonschema:"Optional substring filter"`
	Limit  int    `json:"limit,omitempty" jsonschema:"Max items to return"`
	Offset int    `json:"offset,omitempty" jsonschema:"Offset for pagination"`
}

type mediaDeleteToolInput struct {
	ID         string `json:"id" jsonschema:"Registered media asset ID"`
	DeleteFile bool   `json:"delete_file,omitempty" jsonschema:"Also delete underlying file on disk inside media directory"`
}

type mediaRegisterInputToolInput struct {
	Path       string `json:"path" jsonschema:"Local media file path inside trusted directory"`
	Kind       string `json:"kind,omitempty" jsonschema:"Optional asset kind override: image|video|audio"`
	SourceNode string `json:"source_node,omitempty" jsonschema:"Optional source tag"`
}

type subagentRunToolInput struct {
	Name     string `json:"name" jsonschema:"Subagent slug listed in <subagents>"`
	Task     string `json:"task" jsonschema:"Focused task brief for the subagent to execute in its isolated context"`
	Context  string `json:"context,omitempty" jsonschema:"Optional background context or constraints to pass to the subagent"`
	Provider string `json:"provider,omitempty" jsonschema:"Optional explicit provider override (claude, codex, antigravity) validated against active auth"`
	Model    string `json:"model,omitempty" jsonschema:"Optional explicit model override for the target provider"`
}

// mcpServerInstructions is the short MCP-level reminder (the full rules are the provider's system prompt).
const mcpServerInstructions = "DezuxkStudio's own tools. Follow the DezuxkStudio Assistant rules from your system prompt; " +
	"call workflow_list_specs before running a feature."

func mcpJSON(data any) (*mcp.CallToolResult, any, error) {
	b, err := json.Marshal(data)
	if err != nil {
		return nil, nil, err
	}
	// Text only: some clients pass both text and structuredContent to the model, doubling every result.
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}, nil, nil
}

func mcpError(msg string) (*mcp.CallToolResult, any, error) {
	payload := map[string]any{"ok": false, "error": msg}
	b, _ := json.Marshal(payload)
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}, nil, nil
}

// toolDoc is a registered MCP tool's name and description, used to build the prompt's <tools> layer
// and the capabilities snapshot.
type toolDoc struct{ Name, Description string }

// mcpToolset is the MCP server together with the list of the tools registered on it.
type mcpToolset struct {
	server *mcp.Server
	docs   []toolDoc
	filter func(string) bool
}

func addMCPTool[I any](ts *mcpToolset, name, description string, fn func(context.Context, I) (*mcp.CallToolResult, any, error)) {
	if ts.filter != nil && !ts.filter(name) {
		return
	}
	ts.docs = append(ts.docs, toolDoc{Name: name, Description: description})
	mcp.AddTool(ts.server, &mcp.Tool{Name: name, Description: description},
		func(ctx context.Context, _ *mcp.CallToolRequest, in I) (*mcp.CallToolResult, any, error) {
			return fn(ctx, in)
		})
}

// needsApproval queues an action for the user's decision and returns the standard tool response.
// Inside a subagent, actions requiring interactive user approval are blocked rather than queued.
func (s *Service) needsApproval(ctx context.Context, tool, nodeType string, rawInput any, title, summary string, exec func(context.Context) (any, error)) (*mcp.CallToolResult, any, error) {
	if marker, isSub := subagentFromContext(ctx); isSub {
		return mcpJSON(map[string]any{
			"status":   "approval_blocked_in_subagent",
			"tool":     tool,
			"subagent": marker.Name,
			"summary":  summary,
			"message":  "This action requires user approval and cannot be executed or queued inside a subagent. Report this recommendation and parameters back to the root agent so it can propose approval to the user.",
		})
	}
	req, err := s.queueApprovalRecord(ctx, tool, nodeType, rawInput, title, summary, exec)
	if err != nil {
		return mcpError(err.Error())
	}
	return mcpJSON(map[string]any{
		"status":      "needs_approval",
		"approval_id": req.ID,
		"summary":     summary,
		"message":     "This action changes the user's files and is waiting for Approve/Reject in the DezuxkStudio panel. Tell the user what will happen and stop; do not claim it is done.",
	})
}

// toolDocs returns the registered MCP tools (static for the service's lifetime, built once).
func (s *Service) toolDocs() []toolDoc {
	s.toolDocsOnce.Do(func() { s.docs = s.buildToolset().docs })
	return s.docs
}

func (s *Service) mcpInstructions() string {
	if s.developerMode {
		return "DezuxkStudio tools (developer mode active); call workflow_list_specs before running an app feature."
	}
	return mcpServerInstructions
}

// BuildMCPServer returns a new MCP server with every DezuxkStudio tool registered.
func (s *Service) BuildMCPServer() *mcp.Server { return s.buildMCPServer() }

// buildMCPServer returns a new MCP server with every DezuxkStudio tool registered.
func (s *Service) buildMCPServer() *mcp.Server { return s.buildToolset().server }

// buildMCPServerForTools returns a scoped MCP server restricted to allowedTools (never includes subagent_run).
func (s *Service) buildMCPServerForTools(allowedTools []string) *mcp.Server {
	allow := make(map[string]bool, len(allowedTools))
	for _, name := range allowedTools {
		name = strings.TrimSpace(name)
		if name != "" && name != "subagent_run" {
			allow[name] = true
		}
	}
	return s.buildToolsetFiltered(func(name string) bool {
		return name != "subagent_run" && allow[name]
	}).server
}

func (s *Service) buildToolset() *mcpToolset {
	return s.buildToolsetFiltered(nil)
}

func (s *Service) buildToolsetFiltered(filter func(string) bool) *mcpToolset {
	// Every provider already receives the full profile as its system prompt. MCP clients may copy server
	// instructions into each tool's description (Codex does: 16 tools Ã— ~9k characters â‰ˆ 38k tokens), so
	// the server only states a one-line reminder.
	server := &mcpToolset{
		server: mcp.NewServer(&mcp.Implementation{Name: mcpServerName, Version: s.appVersion}, &mcp.ServerOptions{
			Instructions: s.mcpInstructions(),
		}),
		filter: filter,
	}

	addMCPTool(server, "studio_list_capabilities",
		"App features, managed tools, preferences, current screen and trusted folders.",
		func(ctx context.Context, _ struct{}) (*mcp.CallToolResult, any, error) {
			return mcpJSON(s.buildCapabilitiesSnapshot(ctx))
		})

	addMCPTool(server, "workflow_list_specs",
		"Inputs, settings (options, defaults) and outputs of every app feature. Read before running one.",
		func(ctx context.Context, _ struct{}) (*mcp.CallToolResult, any, error) {
			if s.workflow == nil {
				return mcpError("workflow service is unavailable")
			}
			return mcpJSON(map[string]any{"specs": s.workflow.Specs(ctx)})
		})

	addMCPTool(server, "workflow_list_templates",
		"Canonical validated multi-node Studio workflow DAG templates ready to adapt and run.",
		func(_ context.Context, _ struct{}) (*mcp.CallToolResult, any, error) {
			if s.workflow == nil {
				return mcpError("workflow service is unavailable")
			}
			lister, ok := s.workflow.(WorkflowTemplateLister)
			if !ok {
				return mcpError("workflow templates are unavailable")
			}
			return mcpJSON(contracts.WorkflowTemplatesResult{Templates: lister.Templates()})
		})

	addMCPTool(server, "workflow_run_node",
		"Run one app feature like its screen does. Destructive settings and paid AI generation nodes wait for user approval unless auto-approved in trusted folders.",
		func(ctx context.Context, in runNodeToolInput) (*mcp.CallToolResult, any, error) {
			if s.workflow == nil {
				return mcpError("workflow service is unavailable")
			}
			nodeType := strings.TrimSpace(in.Type)
			spec, ok := specByType(s.workflow.Specs(ctx), nodeType)
			if !ok {
				return mcpError(fmt.Sprintf("unknown node type %q; call workflow_list_specs for the available features", nodeType))
			}
			prep, err := s.prepareNodeInput(spec, in.Input, nil, in.Recursive)
			if err != nil {
				return mcpError(err.Error())
			}
			raw, err := json.Marshal(prep.Input)
			if err != nil {
				return mcpError(fmt.Sprintf("invalid input: %v", err))
			}
			run := func(execCtx context.Context) (any, error) {
				defer s.scrubSecretParams(context.WithoutCancel(execCtx), spec, prep.Input)
				return s.workflow.RunNode(engine.WithFileGuard(execCtx, s.CheckTrustedFile), nodeType, raw)
			}
			if len(prep.Destructive) > 0 || isPaidWorkflowNode(nodeType, prep.Input) {
				if s.canAutoApproveNode(nodeType, prep) {
					res, err := run(ctx)
					if err != nil {
						return mcpError(err.Error())
					}
					return mcpJSON(map[string]any{"ok": true, "ran": prep.summary(spec), "input_files": len(prep.Files), "defaults_applied": prep.Defaults, "auto_approved": true, "result": res})
				}
				return s.needsApproval(ctx, "workflow_run_node", nodeType, prep.Input, "Run "+spec.Label, prep.summary(spec), run)
			}
			res, err := run(ctx)
			if err != nil {
				return mcpError(err.Error())
			}
			return mcpJSON(map[string]any{"ok": true, "ran": prep.summary(spec), "input_files": len(prep.Files), "defaults_applied": prep.Defaults, "result": res})
		})

	addMCPTool(server, "workflow_run_graph",
		"Run several features as a workflow (DAG). Destructive settings and paid AI generation nodes wait for user approval unless auto-approved in trusted folders.",
		func(ctx context.Context, in runGraphToolInput) (*mcp.CallToolResult, any, error) {
			if s.workflow == nil {
				return mcpError("workflow service is unavailable")
			}
			specs := s.workflow.Specs(ctx)
			g, prepared, err := s.prepareGraph(specs, engine.Graph{Nodes: in.graphNodes(), Edges: in.Edges}, in.Recursive)
			if err != nil {
				return mcpError(err.Error())
			}
			var parts []string
			requiresApproval := false
			for i, p := range prepared {
				spec, _ := specByType(specs, g.Nodes[i].Type)
				parts = append(parts, p.summary(spec))
				requiresApproval = requiresApproval || len(p.Destructive) > 0 || isPaidWorkflowNode(g.Nodes[i].Type, p.Input)
			}
			summary := fmt.Sprintf("Workflow (%d steps): %s", len(g.Nodes), strings.Join(parts, " â†’ "))
			run := func(execCtx context.Context) (any, error) {
				defer func() {
					for i, p := range prepared {
						spec, _ := specByType(specs, g.Nodes[i].Type)
						s.scrubSecretParams(context.WithoutCancel(execCtx), spec, p.Input)
					}
				}()
				return s.workflow.RunGraph(engine.WithFileGuard(execCtx, s.CheckTrustedFile), g)
			}
			canAutoApprove := s.skipTrustedApproval()
			if canAutoApprove {
				for i, p := range prepared {
					if (len(p.Destructive) > 0 || isPaidWorkflowNode(g.Nodes[i].Type, p.Input)) && !s.canAutoApproveNode(g.Nodes[i].Type, p) {
						canAutoApprove = false
						break
					}
				}
			}
			if requiresApproval {
				if canAutoApprove {
					res, err := run(ctx)
					if err != nil {
						return mcpError(err.Error())
					}
					return mcpJSON(map[string]any{"ok": true, "ran": summary, "auto_approved": true, "result": res})
				}
				return s.needsApproval(ctx, "workflow_run_graph", "graph", g, "Run workflow", summary, run)
			}
			res, err := run(ctx)
			if err != nil {
				return mcpError(err.Error())
			}
			return mcpJSON(map[string]any{"ok": true, "ran": summary, "result": res})
		})

	addMCPTool(server, "binaries_list",
		"Managed external tools (e.g. ffmpeg) with status and version.",
		func(ctx context.Context, _ struct{}) (*mcp.CallToolResult, any, error) {
			if s.binaries == nil {
				return mcpError("binaries service is unavailable")
			}
			items, err := s.binaries.List(ctx)
			if err != nil {
				return mcpError(err.Error())
			}
			return mcpJSON(map[string]any{"binaries": items})
		})

	addMCPTool(server, "binaries_download",
		"Propose downloading a managed tool (needs user approval).",
		func(ctx context.Context, in binaryIDToolInput) (*mcp.CallToolResult, any, error) {
			if s.binaries == nil {
				return mcpError("binaries service is unavailable")
			}
			id := domainbinaries.BinaryID(strings.TrimSpace(in.ID))
			if err := domainbinaries.ValidateID(id); err != nil {
				return mcpError(err.Error())
			}
			return s.needsApproval(ctx, "binaries_download", "binary", in,
				fmt.Sprintf("Download binary %s", id),
				fmt.Sprintf("Download and install official binary %q into DezuxkStudio tools directory.", id),
				func(execCtx context.Context) (any, error) { return s.binaries.Download(execCtx, id) })
		})

	addMCPTool(server, "preferences_update",
		"Change theme (system|light|dark) or language (en|vi).",
		func(ctx context.Context, in preferencesUpdateToolInput) (*mcp.CallToolResult, any, error) {
			if s.preferences == nil {
				return mcpError("preferences service is unavailable")
			}
			var patch domainprefs.Patch
			if t := strings.TrimSpace(in.Theme); t != "" {
				th := domainprefs.Theme(t)
				patch.Theme = &th
			}
			if l := strings.TrimSpace(in.Language); l != "" {
				lang := domainprefs.Language(l)
				patch.Language = &lang
			}
			updated, err := s.preferences.Update(ctx, patch)
			if err != nil {
				return mcpError(err.Error())
			}
			return mcpJSON(updated)
		})

	addMCPTool(server, "diagnostics_export",
		"Export a diagnostics bundle for troubleshooting.",
		func(ctx context.Context, _ struct{}) (*mcp.CallToolResult, any, error) {
			if s.diagnostics == nil {
				return mcpError("diagnostics service is unavailable")
			}
			bundle, err := s.diagnostics.Export(ctx)
			if err != nil {
				return mcpError(err.Error())
			}
			return mcpJSON(bundle)
		})

	addMCPTool(server, "workspace_list_files",
		"List a folder or subfolder tree (supports recursive=true; protected files are hidden).",
		func(_ context.Context, in listFilesToolInput) (*mcp.CallToolResult, any, error) {
			return s.handleWorkspaceListFiles(in)
		})

	addMCPTool(server, "workspace_read_file",
		"Open a text file (supports start_line/end_line chunked reads past 64 KiB), image, or media metadata.",
		func(ctx context.Context, in readFileToolInput) (*mcp.CallToolResult, any, error) {
			trimmed := strings.TrimSpace(in.Path)
			if strings.HasPrefix(trimmed, "asset:") {
				meta, err := s.inspectMediaAsset(ctx, strings.TrimPrefix(trimmed, "asset:"))
				if err != nil {
					return mcpError(err.Error())
				}
				return mcpJSON(meta)
			}
			target, err := s.policy.ValidateRead(in.Path)
			if err != nil {
				return mcpError(err.Error())
			}
			info, err := os.Stat(target)
			if err != nil {
				return mcpError(err.Error())
			}
			if info.IsDir() {
				return mcpError("target path is a folder; use workspace_list_files")
			}
			switch class := s.policy.Classify(target); class {
			case FileClassImage:
				if info.Size() > maxImageReadBytes {
					return mcpJSON(map[string]any{"path": target, "class": class, "size": info.Size(), "note": "image too large to display; metadata only"})
				}
				b, err := os.ReadFile(target)
				if err != nil {
					return mcpError(err.Error())
				}
				mimeType := mime.TypeByExtension(strings.ToLower(filepath.Ext(target)))
				meta, _ := json.Marshal(map[string]any{"path": target, "class": class, "size": info.Size()})
				return &mcp.CallToolResult{Content: []mcp.Content{
					&mcp.TextContent{Text: string(meta)},
					&mcp.ImageContent{Data: b, MIMEType: mimeType},
				}}, nil, nil
			case FileClassVideo, FileClassAudio:
				return mcpJSON(map[string]any{"path": target, "class": class, "size": info.Size(), "modified": info.ModTime()})
			}
			return s.handleWorkspaceReadTextSlice(target, info, in.StartLine, in.EndLine)
		})

	addMCPTool(server, "workspace_read_document",
		"Extract paged plain text from .docx, .odt, .rtf, or .pdf documents (offset_chars/limit_chars).",
		func(ctx context.Context, in readDocumentToolInput) (*mcp.CallToolResult, any, error) {
			return s.handleWorkspaceReadDocument(ctx, in)
		})

	addMCPTool(server, "workspace_search_text",
		"Search for text across readable files in a folder and its subfolders.",
		func(ctx context.Context, in searchTextToolInput) (*mcp.CallToolResult, any, error) {
			return s.handleWorkspaceSearchText(ctx, in)
		})

	addMCPTool(server, "workspace_write_file",
		"Create or replace a text file inside DezuxkStudio's workspace, media, or trusted folders.",
		func(_ context.Context, in writeFileToolInput) (*mcp.CallToolResult, any, error) {
			target, err := s.policy.ValidateWrite(in.Path)
			if err != nil {
				return mcpError(err.Error())
			}
			if errMsg := validateJSONWrite(target, in.Content); errMsg != "" {
				return mcpError(errMsg)
			}
			if errMsg := s.validateTextCodeWrite(target, in.Content); errMsg != "" {
				return mcpError(errMsg)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return mcpError(err.Error())
			}
			if err := fsutil.WriteFileAtomic(target, []byte(in.Content), 0o644); err != nil {
				return mcpError(err.Error())
			}
			return mcpJSON(map[string]any{"ok": true, "path": target, "bytes": len(in.Content)})
		})

	addMCPTool(server, "workspace_edit_file",
		"Append to or replace a section (old_text or start_line/end_line) in a text file without rewriting the whole file.",
		func(_ context.Context, in editFileToolInput) (*mcp.CallToolResult, any, error) {
			return s.handleWorkspaceEditFile(in)
		})

	addMCPTool(server, "workspace_move_file",
		"Move or rename a file within trusted folders, keeping its type.",
		func(ctx context.Context, in moveFileToolInput) (*mcp.CallToolResult, any, error) {
			src, dst, err := s.policy.ValidateMove(in.Source, in.Destination)
			if err != nil {
				return mcpError(err.Error())
			}
			st, err := os.Stat(src)
			if err != nil {
				return mcpError(err.Error())
			}
			if st.IsDir() {
				return mcpError("moving whole folders is not supported; move the files inside it")
			}
			_, dstErr := os.Stat(dst)
			dstExists := dstErr == nil
			if dstExists && !in.Overwrite {
				return mcpError(fmt.Sprintf("destination %q already exists (set overwrite=true to replace it)", dst))
			}
			if dstExists && in.Overwrite && !s.skipTrustedApproval() {
				return s.needsApproval(ctx, "workspace_move_file", "", in, "Overwrite file on move",
					fmt.Sprintf("Move %s overwriting existing %s", filepath.Base(src), filepath.Base(dst)),
					func(context.Context) (any, error) { return s.executeWorkspaceMove(in) })
			}
			res, err := s.executeWorkspaceMove(in)
			if err != nil {
				return mcpError(err.Error())
			}
			return mcpJSON(res)
		})

	addMCPTool(server, "workspace_delete_file",
		"Delete a file inside DezuxkStudio's workspace, media, or trusted folders.",
		func(ctx context.Context, in deleteFileToolInput) (*mcp.CallToolResult, any, error) {
			target, err := s.policy.ValidateDelete(in.Path)
			if err != nil {
				return mcpError(err.Error())
			}
			info, err := os.Stat(target)
			if err != nil {
				return mcpError(err.Error())
			}
			if info.IsDir() {
				return mcpError("deleting folders is not allowed")
			}
			if !s.skipTrustedApproval() {
				return s.needsApproval(ctx, "workspace_delete_file", "", in, "Delete file",
					fmt.Sprintf("Delete file %s", target),
					func(context.Context) (any, error) { return s.executeWorkspaceDelete(in.Path) })
			}
			res, err := s.executeWorkspaceDelete(in.Path)
			if err != nil {
				return mcpError(err.Error())
			}
			return mcpJSON(res)
		})

	addMCPTool(server, "skill_read",
		"Load a skill's full instructions (SKILL.md), a companion resource, or a shared SSOT contract (name=\"shared\", resource=\"<file>.md\") on demand.",
		func(_ context.Context, in skillReadToolInput) (*mcp.CallToolResult, any, error) {
			if s.customizations == nil {
				return mcpError("customizations storage is unavailable")
			}
			skillSlug := strings.TrimPrefix(strings.TrimSpace(strings.ToLower(in.Name)), "/")
			sk, content, err := s.customizations.ReadSkill(skillSlug, in.Resource)
			if err != nil {
				return mcpError(err.Error())
			}
			return mcpJSON(map[string]any{
				"name":        sk.Name,
				"description": sk.Description,
				"resources":   sk.Resources,
				"content":     content,
			})
		})

	addMCPTool(server, "system_check_update",
		"Check if a newer official DezuxkStudio release is available.",
		func(ctx context.Context, _ struct{}) (*mcp.CallToolResult, any, error) {
			if s.update == nil {
				return mcpError("update checker is unavailable")
			}
			info, err := s.update.Check(ctx)
			if err != nil {
				return mcpError(err.Error())
			}
			return mcpJSON(info)
		})

	addMCPTool(server, "binaries_probe",
		"Re-probe a managed external binary (e.g. ffmpeg, yt-dlp) on PATH or custom path to refresh its status and version.",
		func(ctx context.Context, in binaryIDToolInput) (*mcp.CallToolResult, any, error) {
			if s.binaries == nil {
				return mcpError("binaries service is unavailable")
			}
			id := domainbinaries.BinaryID(strings.TrimSpace(in.ID))
			if err := domainbinaries.ValidateID(id); err != nil {
				return mcpError(err.Error())
			}
			info, err := s.binaries.Probe(ctx, id)
			if err != nil {
				return mcpError(err.Error())
			}
			return mcpJSON(info)
		})

	addMCPTool(server, "media_list",
		"List registered media library assets with optional kind filter (image|video|audio) and text search.",
		func(ctx context.Context, in mediaListToolInput) (*mcp.CallToolResult, any, error) {
			if s.media == nil {
				return mcpError("media service is unavailable")
			}
			res, err := s.media.List(ctx, contracts.MediaListPayload{
				Kind:   strings.TrimSpace(in.Kind),
				Search: strings.TrimSpace(in.Search),
				Limit:  in.Limit,
				Offset: in.Offset,
			})
			if err != nil {
				return mcpError(err.Error())
			}
			return mcpJSON(res)
		})

	addMCPTool(server, "media_delete",
		"Delete a registered media asset record (and optionally its underlying file on disk; always requires user approval).",
		func(ctx context.Context, in mediaDeleteToolInput) (*mcp.CallToolResult, any, error) {
			if s.media == nil {
				return mcpError("media service is unavailable")
			}
			id := strings.TrimSpace(in.ID)
			if id == "" {
				return mcpError("asset id is required")
			}
			summary := fmt.Sprintf("Delete media asset %s", id)
			if in.DeleteFile {
				summary += " and remove its file from disk"
			}
			return s.needsApproval(ctx, "media_delete", "", in, "Delete media asset", summary, func(execCtx context.Context) (any, error) {
				if err := s.media.Delete(engine.WithFileGuard(execCtx, s.CheckTrustedFile), id, in.DeleteFile); err != nil {
					return nil, err
				}
				return map[string]any{"ok": true, "deleted_id": id, "delete_file": in.DeleteFile}, nil
			})
		})

	addMCPTool(server, "media_register_input",
		"Register a local image, video, or audio file into DezuxkStudio's media library and return its asset record.",
		func(ctx context.Context, in mediaRegisterInputToolInput) (*mcp.CallToolResult, any, error) {
			if s.media == nil {
				return mcpError("media service is unavailable")
			}
			target, err := s.policy.ValidateRead(in.Path)
			if err != nil {
				return mcpError(err.Error())
			}
			item, err := s.media.RegisterInput(engine.WithFileGuard(ctx, s.CheckTrustedFile), contracts.MediaRegisterInputPayload{
				FilePath:   target,
				Kind:       strings.TrimSpace(in.Kind),
				SourceNode: strings.TrimSpace(in.SourceNode),
			})
			if err != nil {
				return mcpError(err.Error())
			}
			return mcpJSON(item)
		})

	addMCPTool(server, "media_inspect_asset",
		"Inspect metadata (mime_type, dimensions, duration, size, registered_root) of a registered media asset by asset_id safely without exposing raw paths or signed tickets.",
		func(ctx context.Context, in inspectAssetToolInput) (*mcp.CallToolResult, any, error) {
			meta, err := s.inspectMediaAsset(ctx, in.AssetID)
			if err != nil {
				return mcpError(err.Error())
			}
			return mcpJSON(meta)
		})

	addMCPTool(server, "subagent_run",
		"Delegate a focused sub-task to a specialized isolated subagent worker (supports parallel calls and optional provider/model overrides).",
		func(ctx context.Context, in subagentRunToolInput) (*mcp.CallToolResult, any, error) {
			if _, isSub := subagentFromContext(ctx); isSub {
				return mcpError("subagent_run cannot be invoked from inside a subagent")
			}
			res, err := s.runSubagentTool(ctx, in)
			if err != nil {
				return mcpError(err.Error())
			}
			return mcpJSON(res)
		})

	s.registerStudioTools(server)
	s.registerEditorTools(server)
	s.registerUITools(server)

	return server
}

func (s *Service) buildCapabilitiesSnapshot(ctx context.Context) map[string]any {
	s.mu.Lock()
	ui := s.uiContext.normalized()
	s.mu.Unlock()

	// Group 1: what DezuxkStudio itself can do (real features, read live from the app).
	type featureSummary struct {
		Type        string   `json:"type"`
		Name        string   `json:"name"`
		Description string   `json:"description"`
		Inputs      []string `json:"inputs,omitempty"`
		Settings    []string `json:"settings,omitempty"`
	}
	var features []featureSummary
	if s.workflow != nil {
		for _, sp := range s.workflow.Specs(ctx) {
			f := featureSummary{Type: sp.Type, Name: sp.Label, Description: sp.Description}
			for _, p := range sp.Inputs {
				f.Inputs = append(f.Inputs, fmt.Sprintf("%s (%s)", p.Name, p.Type))
			}
			for _, p := range sp.Params {
				f.Settings = append(f.Settings, p.Name)
			}
			features = append(features, f)
		}
	}
	appFeatures := map[string]any{
		"note":              "App features; details in workflow_list_specs.",
		"workflow_features": features,
		"tools":             s.toolNames(),
	}
	if s.binaries != nil {
		if bins, err := s.binaries.List(ctx); err == nil {
			// Only what the agent needs to decide; paths and descriptions are in binaries_list.
			type binarySummary struct {
				ID          domainbinaries.BinaryID `json:"id"`
				Status      domainbinaries.Status   `json:"status"`
				Version     string                  `json:"version,omitempty"`
				CanDownload bool                    `json:"can_download,omitempty"`
			}
			summary := make([]binarySummary, 0, len(bins))
			for _, b := range bins {
				summary = append(summary, binarySummary{ID: b.ID, Status: b.Status, Version: b.Version, CanDownload: b.CanDownload})
			}
			appFeatures["binaries"] = summary
		}
	}
	if s.preferences != nil {
		if prefs, err := s.preferences.Get(ctx); err == nil {
			appFeatures["preferences"] = prefs
		}
	}

	if providers := s.providerSnapshot(ctx); providers != nil {
		appFeatures["providers"] = providers
	}
	if s.studio != nil {
		if studioList, err := s.studio.ListProjects(engine.WithFileGuard(ctx, s.CheckTrustedFile)); err == nil {
			appFeatures["studio"] = studioList
		}
	}
	if s.editor != nil {
		if editorList, err := s.editor.ListProjects(engine.WithFileGuard(ctx, s.CheckTrustedFile)); err == nil {
			appFeatures["editor"] = editorList
		}
	}

	// Group 2: what the assistant does by itself. These are NOT DezuxkStudio features and must never be presented as such.
	assistantExtras := map[string]any{
		"note": "NOT DezuxkStudio features: the assistant does these itself, in the chat or with its file tools.",
		"items": []string{
			"Write video scripts, storyboards, voice-over text and captions",
			"Translate text and subtitles between human languages",
			"Write and refine prompts for image, video and AI generation",
			"Analyze documents, images, subtitles and media metadata",
			"Organize files inside DezuxkStudio's workspace, media, and trusted folders: list, read, create text files, move/rename, delete",
		},
	}

	return map[string]any{
		"app":                   clientName,
		"version":               s.appVersion,
		"developer_mode":        s.developerMode,
		"current_screen":        ui,
		"dezuxkstudio_features": appFeatures,
		"assistant_extras":      assistantExtras,
		// The access rules themselves are in the system prompt; only the folders are data.
		"trusted_folders": s.policy.Roots(),
		"workspace_dir":   s.getWorkspaceDir(),
	}
}

// toolNames lists every registered MCP tool, generated from the registrations.
func (s *Service) toolNames() []string {
	docs := s.toolDocs()
	names := make([]string, len(docs))
	for i, d := range docs {
		names[i] = d.Name
	}
	return names
}

func isPaidWorkflowNode(nodeType string, input map[string]any) bool {
	switch strings.TrimSpace(nodeType) {
	case contracts.NodeTypeImageGenerate,
		contracts.NodeTypeVideoGenerate,
		contracts.NodeTypeTTSGenerate,
		contracts.NodeTypeLipSyncGenerate,
		contracts.NodeTypeMaskEdit,
		contracts.NodeTypeScriptNormalize,
		contracts.NodeTypeExtractAssets,
		contracts.NodeTypeAuthorShotPrompts:
		return true
	case contracts.NodeTypeTTSDubMux:
		raw, ok := input["audio_path"]
		if !ok || raw == nil {
			return true
		}
		if str, ok := raw.(string); ok {
			return strings.TrimSpace(str) == ""
		}
		return strings.TrimSpace(fmt.Sprint(raw)) == ""
	case contracts.NodeTypeQCReview:
		if skip, ok := input["skip_vision"].(bool); ok && skip {
			return false
		}
		return true
	case contracts.NodeTypeEditorAnalyze:
		mode, _ := input["mode"].(string)
		eng, _ := input["engine"].(string)
		return isPaidEditorAnalyzeMode(mode, eng)
	default:
		return false
	}
}

func isPaidEditorAnalyzeMode(mode, engineName string) bool {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "scene_tags":
		return true
	case "transcript":
		return strings.ToLower(strings.TrimSpace(engineName)) != "whisper_cpp"
	default:
		return false
	}
}

func (s *Service) canAutoApproveNode(nodeType string, prep preparedNodeInput) bool {
	if nodeType == "tool.provider_delete" || !s.skipTrustedApproval() {
		return false
	}
	if len(prep.Files)+len(prep.Folders)+len(prep.OutputDirs) == 0 {
		for _, fallbackDir := range []string{s.getMediaDir(), s.getWorkspaceDir()} {
			if strings.TrimSpace(fallbackDir) != "" {
				prep.OutputDirs = []string{fallbackDir}
				break
			}
		}
	}
	return allFileTargetsTrusted(s.policy, prep)
}

func (s *Service) redactApprovalInput(ctx context.Context, tool, nodeType string, rawInput any) any {
	if s.workflow == nil || rawInput == nil {
		return rawInput
	}
	redactMap := func(spec engine.Spec, inMap map[string]any) (map[string]any, bool) {
		var cloned map[string]any
		for _, p := range spec.Params {
			if !p.Secret {
				continue
			}
			v, _ := inMap[p.Name].(string)
			if strings.TrimSpace(v) == "" {
				continue
			}
			if cloned == nil {
				cloned = maps.Clone(inMap)
			}
			cloned[p.Name] = "[REDACTED]"
		}
		if cloned != nil {
			s.scrubSecretParams(ctx, spec, inMap)
			return cloned, true
		}
		return inMap, false
	}

	switch tool {
	case "workflow_run_node":
		inMap, ok := rawInput.(map[string]any)
		if !ok {
			return rawInput
		}
		spec, ok := specByType(s.workflow.Specs(ctx), nodeType)
		if !ok {
			return rawInput
		}
		redacted, changed := redactMap(spec, inMap)
		if changed {
			return redacted
		}
		return rawInput
	case "workflow_run_graph":
		g, ok := rawInput.(engine.Graph)
		if !ok {
			return rawInput
		}
		specs := s.workflow.Specs(ctx)
		nodes := make([]engine.GraphNode, len(g.Nodes))
		copy(nodes, g.Nodes)
		anyChanged := false
		for i, n := range nodes {
			if len(n.Params) == 0 {
				continue
			}
			spec, ok := specByType(specs, n.Type)
			if !ok {
				continue
			}
			var inMap map[string]any
			if json.Unmarshal(n.Params, &inMap) != nil {
				continue
			}
			if redacted, changed := redactMap(spec, inMap); changed {
				if raw, err := json.Marshal(redacted); err == nil {
					nodes[i].Params = raw
					anyChanged = true
				}
			}
		}
		if anyChanged {
			return engine.Graph{Nodes: nodes, Edges: g.Edges}
		}
		return rawInput
	default:
		return rawInput
	}
}

func (s *Service) queueApprovalRecord(ctx context.Context, tool, nodeType string, rawInput any, title, summary string, execFn func(context.Context) (any, error)) (domainagent.ApprovalRequest, error) {
	s.mu.Lock()
	pid := s.activeID
	convID := s.conversationID
	depth := s.continuationDepth
	s.mu.Unlock()

	now := time.Now()
	if strings.TrimSpace(convID) == "" && s.repo != nil {
		newConvID := uuid.NewString()
		conv := domainagent.Conversation{
			ID:         newConvID,
			ProviderID: pid,
			Title:      title,
			CreatedAt:  now.UnixMilli(),
			UpdatedAt:  now.UnixMilli(),
		}
		if err := s.repo.SaveConversation(ctx, conv); err != nil {
			return domainagent.ApprovalRequest{}, fmt.Errorf("agent: failed to ensure conversation for approval: %w", err)
		}
		s.mu.Lock()
		if strings.TrimSpace(s.conversationID) == "" {
			s.conversationID = newConvID
		}
		convID = s.conversationID
		s.mu.Unlock()
	}

	persistedInput := s.redactApprovalInput(ctx, tool, nodeType, rawInput)
	canonJSON, err := CanonicalJSON(persistedInput)
	if err != nil {
		canonJSON = []byte("{}")
	}
	inputHash := CalculateInputHash(canonJSON)
	appID := uuid.NewString()

	req := domainagent.ApprovalRequest{
		ID:         appID,
		ProviderID: pid,
		Tool:       tool,
		Title:      title,
		Summary:    summary,
		CreatedAt:  now.UTC().Format(time.RFC3339),
	}

	item := pendingApproval{
		id:                appID,
		conversationID:    convID,
		providerID:        pid,
		tool:              tool,
		nodeType:          nodeType,
		title:             title,
		summary:           summary,
		inputJSON:         string(canonJSON),
		inputHash:         inputHash,
		continuationDepth: depth,
		createdAt:         now,
		exec:              execFn,
	}

	if !s.approvals.queueItem(item) {
		max := strconv.Itoa(s.limits.MaxPendingApprovals)
		return req, localize(fmt.Errorf("too many actions are waiting for approval (%s); ask the user to approve or reject them first", max),
			msgTooManyApprovals, map[string]string{"max": max})
	}

	if s.approvalRepo != nil {
		record := &domainagent.ApprovalRecord{
			ID:                appID,
			ConversationID:    convID,
			ToolName:          tool,
			NodeType:          nodeType,
			InputJSON:         string(canonJSON),
			InputHash:         inputHash,
			Status:            contracts.ApprovalStatusPending,
			Decision:          "",
			ResultJSON:        "",
			ErrorText:         "",
			ContinuationDepth: depth,
			CreatedAt:         now.UnixMilli(),
			UpdatedAt:         now.UnixMilli(),
		}
		if insErr := s.approvalRepo.InsertApproval(ctx, record); insErr != nil {
			s.approvals.consume(appID)
			return req, fmt.Errorf("agent: failed to persist approval: %w", insErr)
		}
	}

	s.emitApprovals()
	return req, nil
}

func (s *Service) queueApproval(tool, title, summary string, execFn func(context.Context) (any, error)) (domainagent.ApprovalRequest, error) {
	return s.queueApprovalRecord(context.Background(), tool, "", nil, title, summary, execFn)
}

// inspectMediaAsset looks up a media asset by ID and returns safe metadata,
// strictly omitting raw filesystem paths and signed access tickets.
func (s *Service) inspectMediaAsset(ctx context.Context, id string) (map[string]any, error) {
	id = strings.TrimSpace(strings.TrimPrefix(id, "asset:"))
	if id == "" {
		return nil, fmt.Errorf("media asset ID is empty")
	}

	if insp := s.mediaInspectorService(); insp != nil {
		meta, err := insp.InspectAsset(ctx, id)
		if err != nil {
			return nil, err
		}
		if meta == nil {
			return nil, fmt.Errorf("media asset %q not found", id)
		}
		return map[string]any{
			"ok":              true,
			"asset_id":        meta.AssetID,
			"kind":            meta.Kind,
			"source_node":     meta.SourceNode,
			"registered_root": meta.RegisteredRoot,
			"mime_type":       meta.MIMEType,
			"size_bytes":      meta.SizeBytes,
			"width":           meta.Width,
			"height":          meta.Height,
			"duration_sec":    meta.DurationSec,
			"metadata":        meta.Metadata,
		}, nil
	}

	return nil, fmt.Errorf("media asset %q not found", id)
}
