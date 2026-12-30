// Package mcp implements a zero-dependency Model Context Protocol (MCP)
// stdio JSON-RPC 2.0 server exposing PocketDeploy's local validation,
// verification, offline bundling, manifest checking, and gated deploy preflight.
package mcp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"pocketdeploy/internal/bundle"
	"pocketdeploy/internal/manifest"
	"pocketdeploy/internal/packet"
)

const (
	// ProtocolVersion is the MCP protocol revision advertised by initialize.
	ProtocolVersion = "2024-11-05"
	// MaxLineBytes bounds a single newline-delimited JSON-RPC message on stdio.
	MaxLineBytes = 4 << 20 // 4 MiB

	jsonRPCVersion = "2.0"

	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternalError  = -32603
)

const (
	targetStaticZip       = "static-zip"
	targetOfflineHTML     = "offline-html"
	targetFirebaseHosting = "firebase-hosting"
	targetCloudRun        = "cloud-run"
)

// Server handles newline-delimited MCP JSON-RPC 2.0 messages.
type Server struct {
	version string
}

// New constructs an MCP Server reporting the given PocketDeploy version.
func New(version string) *Server {
	if strings.TrimSpace(version) == "" {
		version = "dev"
	}
	return &Server{version: version}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type initializeResult struct {
	ProtocolVersion string             `json:"protocolVersion"`
	Capabilities    serverCapabilities `json:"capabilities"`
	ServerInfo      serverInfo         `json:"serverInfo"`
}

type serverCapabilities struct {
	Tools map[string]any `json:"tools"`
}

type serverInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type toolsListResult struct {
	Tools []toolDefinition `json:"tools"`
}

type toolDefinition struct {
	Name        string     `json:"name"`
	Description string     `json:"description"`
	InputSchema jsonSchema `json:"inputSchema"`
}

type jsonSchema struct {
	Type                 string                    `json:"type"`
	Properties           map[string]schemaProperty `json:"properties"`
	Required             []string                  `json:"required,omitempty"`
	AdditionalProperties bool                      `json:"additionalProperties"`
}

type schemaProperty struct {
	Type        string   `json:"type"`
	Description string   `json:"description"`
	Enum        []string `json:"enum,omitempty"`
}

type toolCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
	Meta      json.RawMessage `json:"_meta,omitempty"`
}

type toolResult struct {
	Content []contentItem `json:"content"`
	IsError bool          `json:"isError,omitempty"`
}

type contentItem struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type checkSiteArgs struct {
	SitePath string `json:"sitePath"`
	Strict   bool   `json:"strict,omitempty"`
}

type verifyPacketArgs struct {
	PacketPath string `json:"packetPath"`
	SitePath   string `json:"sitePath"`
}

type bundleOfflineHTMLArgs struct {
	SitePath     string `json:"sitePath"`
	OutputPath   string `json:"outputPath"`
	Strict       bool   `json:"strict,omitempty"`
	PortableData bool   `json:"portableData,omitempty"`
}

type bundleOfflineHTMLOutput struct {
	OutputPath string `json:"outputPath"`
	bundle.SingleFileReport
	Error string `json:"error,omitempty"`
}

type validateManifestArgs struct {
	Path  string `json:"path"`
	LanIP string `json:"lanIP,omitempty"`
}

type deploySiteArgs struct {
	SitePath     string `json:"sitePath"`
	ManifestPath string `json:"manifestPath,omitempty"`
	OutputZip    string `json:"outputZip,omitempty"`
	OutputHTML   string `json:"outputHtml,omitempty"`
	Target       string `json:"target,omitempty"`
	Authorized   bool   `json:"authorized,omitempty"`
}

type deploySiteResult struct {
	Status                string   `json:"status"`
	RequiresAuthorization bool     `json:"requiresAuthorization"`
	Target                string   `json:"target"`
	URL                   string   `json:"url"`
	ArtifactPaths         []string `json:"artifactPaths"`
	Fingerprint           string   `json:"fingerprint"`
	Warnings              []string `json:"warnings"`
	Logs                  []string `json:"logs"`
	NextSteps             []string `json:"nextSteps"`
}

// Serve reads newline-delimited JSON-RPC 2.0 requests from r and writes
// single-line JSON-RPC 2.0 responses to w until EOF or an unrecoverable I/O error.
func (s *Server) Serve(r io.Reader, w io.Writer) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), MaxLineBytes)

	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		resp := s.handleLine(line)
		if resp == nil {
			continue
		}
		if err := writeResponse(w, resp); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func (s *Server) handleLine(line []byte) *rpcResponse {
	if !json.Valid(line) {
		return errorResp(nil, codeParseError, "Parse error: invalid JSON")
	}
	var req rpcRequest
	if err := json.Unmarshal(line, &req); err != nil {
		return errorResp(nil, codeInvalidRequest, "Invalid Request: expected a JSON-RPC 2.0 object")
	}

	rawID := bytes.TrimSpace(req.ID)
	hasID := len(rawID) > 0
	if hasID && !isValidID(rawID) {
		return errorResp(nil, codeInvalidRequest, "Invalid Request: id must be a string, number, or null")
	}
	if req.JSONRPC != jsonRPCVersion || strings.TrimSpace(req.Method) == "" {
		return errorResp(rawID, codeInvalidRequest, "Invalid Request: jsonrpc must be \"2.0\" and method is required")
	}

	// JSON-RPC notifications have no id member and never receive a response.
	if !hasID {
		return nil
	}

	switch req.Method {
	case "initialize":
		if err := validateOptionalObject(req.Params); err != nil {
			return errorResp(rawID, codeInvalidParams, err.Error())
		}
		return resultResp(rawID, initializeResult{
			ProtocolVersion: ProtocolVersion,
			Capabilities: serverCapabilities{
				Tools: map[string]any{},
			},
			ServerInfo: serverInfo{
				Name:    "pocketdeploy",
				Version: s.version,
			},
		})
	case "ping":
		if err := validateOptionalObject(req.Params); err != nil {
			return errorResp(rawID, codeInvalidParams, err.Error())
		}
		return resultResp(rawID, map[string]any{})
	case "tools/list":
		if err := validateOptionalObject(req.Params); err != nil {
			return errorResp(rawID, codeInvalidParams, err.Error())
		}
		return resultResp(rawID, toolsListResult{Tools: toolDefinitions()})
	case "tools/call":
		res, rpcErr := s.callTool(req.Params)
		if rpcErr != nil {
			return &rpcResponse{
				JSONRPC: jsonRPCVersion,
				ID:      cloneID(rawID),
				Error:   rpcErr,
			}
		}
		return resultResp(rawID, res)
	default:
		return errorResp(rawID, codeMethodNotFound, fmt.Sprintf("Method not found: %s", req.Method))
	}
}

func (s *Server) callTool(rawParams json.RawMessage) (toolResult, *rpcError) {
	var params toolCallParams
	if err := decodeStrict(rawParams, &params); err != nil {
		return toolResult{}, &rpcError{Code: codeInvalidParams, Message: "Invalid params: " + err.Error()}
	}
	if strings.TrimSpace(params.Name) == "" {
		return toolResult{}, &rpcError{Code: codeInvalidParams, Message: "Invalid params: tool name is required"}
	}

	rawArgs := bytes.TrimSpace(params.Arguments)
	if len(rawArgs) == 0 || bytes.Equal(rawArgs, []byte("null")) {
		rawArgs = []byte("{}")
	}

	switch params.Name {
	case "check_site":
		var args checkSiteArgs
		if err := decodeStrict(rawArgs, &args); err != nil {
			return toolResult{}, invalidParamsErr(err)
		}
		if strings.TrimSpace(args.SitePath) == "" {
			return toolResult{}, invalidParamsErr(errors.New("sitePath is required"))
		}
		return s.toolCheckSite(args)

	case "verify_packet":
		var args verifyPacketArgs
		if err := decodeStrict(rawArgs, &args); err != nil {
			return toolResult{}, invalidParamsErr(err)
		}
		if strings.TrimSpace(args.PacketPath) == "" || strings.TrimSpace(args.SitePath) == "" {
			return toolResult{}, invalidParamsErr(errors.New("packetPath and sitePath are required"))
		}
		return s.toolVerifyPacket(args)

	case "bundle_offline_html":
		var args bundleOfflineHTMLArgs
		if err := decodeStrict(rawArgs, &args); err != nil {
			return toolResult{}, invalidParamsErr(err)
		}
		if strings.TrimSpace(args.SitePath) == "" || strings.TrimSpace(args.OutputPath) == "" {
			return toolResult{}, invalidParamsErr(errors.New("sitePath and outputPath are required"))
		}
		return s.toolBundleOfflineHTML(args)

	case "validate_manifest":
		var args validateManifestArgs
		if err := decodeStrict(rawArgs, &args); err != nil {
			return toolResult{}, invalidParamsErr(err)
		}
		if strings.TrimSpace(args.Path) == "" {
			return toolResult{}, invalidParamsErr(errors.New("path is required"))
		}
		return s.toolValidateManifest(args)

	case "deploy_site":
		var args deploySiteArgs
		if err := decodeStrict(rawArgs, &args); err != nil {
			return toolResult{}, invalidParamsErr(err)
		}
		if strings.TrimSpace(args.SitePath) == "" {
			return toolResult{}, invalidParamsErr(errors.New("sitePath is required"))
		}
		target := args.Target
		if target == "" {
			target = targetStaticZip
		}
		switch target {
		case targetStaticZip, targetOfflineHTML, targetFirebaseHosting, targetCloudRun:
		default:
			return toolResult{}, invalidParamsErr(fmt.Errorf("unsupported target %q", target))
		}
		args.Target = target
		return s.toolDeploySite(args)

	default:
		return toolResult{}, invalidParamsErr(fmt.Errorf("unknown tool %q", params.Name))
	}
}

func (s *Server) toolCheckSite(args checkSiteArgs) (toolResult, *rpcError) {
	proj, err := bundle.FromPath(args.SitePath)
	if err != nil {
		return errorToolResult(err.Error()), nil
	}
	report := proj.Analyze()
	isErr := args.Strict && (len(report.Warnings) > 0 || report.Status == "unsupported")
	return jsonToolResult(report, isErr)
}

func (s *Server) toolVerifyPacket(args verifyPacketArgs) (toolResult, *rpcError) {
	pkt, err := readPacketFile(args.PacketPath)
	if err != nil {
		return errorToolResult(err.Error()), nil
	}
	proj, err := bundle.FromPath(args.SitePath)
	if err != nil {
		return errorToolResult(err.Error()), nil
	}
	res := packet.Verify(pkt, proj)
	return jsonToolResult(res, !res.Matched)
}

func (s *Server) toolBundleOfflineHTML(args bundleOfflineHTMLArgs) (toolResult, *rpcError) {
	proj, err := bundle.FromPath(args.SitePath)
	if err != nil {
		return errorToolResult(err.Error()), nil
	}
	htmlBytes, report, buildErr := proj.WriteSingleFile(bundle.SingleFileOptions{
		Strict:       args.Strict,
		PortableData: args.PortableData,
	})
	if buildErr != nil {
		return jsonToolResult(bundleOfflineHTMLOutput{
			OutputPath:       "",
			SingleFileReport: report,
			Error:            buildErr.Error(),
		}, true)
	}
	if err := writeExclusive(args.OutputPath, htmlBytes); err != nil {
		return jsonToolResult(bundleOfflineHTMLOutput{
			OutputPath:       "",
			SingleFileReport: report,
			Error:            err.Error(),
		}, true)
	}
	return jsonToolResult(bundleOfflineHTMLOutput{
		OutputPath:       args.OutputPath,
		SingleFileReport: report,
	}, false)
}

func (s *Server) toolValidateManifest(args validateManifestArgs) (toolResult, *rpcError) {
	m, projectDir, err := manifest.Load(args.Path)
	if err != nil {
		return errorToolResult(err.Error()), nil
	}
	report := manifest.Validate(m, projectDir)
	profile := manifest.ValidateGoogleProfile(m, projectDir, args.LanIP, os.LookupEnv)
	report.GoogleProfile = &profile
	return jsonToolResult(report, !report.Valid)
}

func (s *Server) toolDeploySite(args deploySiteArgs) (toolResult, *rpcError) {
	res := deploySiteResult{
		Target:        args.Target,
		URL:           "",
		ArtifactPaths: []string{},
		Warnings:      []string{},
		Logs:          []string{},
		NextSteps:     []string{},
	}

	proj, err := bundle.FromPath(args.SitePath)
	if err != nil {
		res.Status = "blocked"
		res.RequiresAuthorization = isCloudTarget(args.Target) && !args.Authorized
		res.Logs = append(res.Logs, fmt.Sprintf("Failed to load site %q: %v", args.SitePath, err))
		res.NextSteps = append(res.NextSteps, "Provide a valid built website folder, HTML file, or ZIP snapshot containing index.html.")
		return jsonToolResult(res, true)
	}

	compat := proj.Analyze()
	res.Fingerprint = compat.Fingerprint
	res.Warnings = append(res.Warnings, compat.Warnings...)
	res.Logs = append(res.Logs, fmt.Sprintf(
		"Loaded site %q (%d files, %d bytes, status=%s, fingerprint=%s)",
		compat.Name, compat.Files, compat.Bytes, compat.Status, compat.Fingerprint,
	))

	blocked := false
	if compat.Status == "unsupported" {
		blocked = true
		res.Logs = append(res.Logs, "Site preflight status is unsupported; fix blocking issues before packaging or deploying.")
		res.NextSteps = append(res.NextSteps, "Build the site and point sitePath at the built output folder containing index.html.")
	}

	if strings.TrimSpace(args.ManifestPath) != "" {
		m, projectDir, err := manifest.Load(args.ManifestPath)
		if err != nil {
			blocked = true
			res.Logs = append(res.Logs, fmt.Sprintf("Failed to load manifest %q: %v", args.ManifestPath, err))
			res.NextSteps = append(res.NextSteps, "Fix the manifest path or JSON syntax and rerun validate_manifest.")
		} else {
			mReport := manifest.Validate(m, projectDir)
			profile := manifest.ValidateGoogleProfile(m, projectDir, "", os.LookupEnv)
			mReport.GoogleProfile = &profile
			res.Logs = append(res.Logs, fmt.Sprintf(
				"Validated manifest at %s (valid=%t, authConfigured=%t, issues=%d)",
				args.ManifestPath, mReport.Valid, mReport.AuthConfigured, len(mReport.Issues),
			))
			if mReport.GoogleProfile != nil && mReport.GoogleProfile.Enabled && !mReport.AuthConfigured {
				msg := "Google sign-in is not configured yet (authConfigured=false)."
				res.Warnings = append(res.Warnings, msg)
				res.Logs = append(res.Logs, msg)
			}
			if !mReport.Valid {
				blocked = true
				res.Logs = append(res.Logs, "Manifest validation failed; resolve all reported issues before proceeding.")
				res.NextSteps = append(res.NextSteps, "Run validate_manifest to inspect the manifest issues and resolve them before retrying deploy_site.")
			}
		}
	}

	if blocked {
		res.Status = "blocked"
		res.RequiresAuthorization = isCloudTarget(args.Target) && !args.Authorized
		return jsonToolResult(res, true)
	}

	switch args.Target {
	case targetStaticZip:
		if strings.TrimSpace(args.OutputZip) == "" {
			res.Status = "ready_to_package"
			res.RequiresAuthorization = false
			res.ArtifactPaths = []string{}
			res.Logs = append(res.Logs, "Preflight passed; outputZip was not specified so no ZIP file was written yet.")
			res.NextSteps = append(res.NextSteps, fmt.Sprintf("Call deploy_site with outputZip to write the archive, or run: pocketdeploy pack -o site.zip %q", args.SitePath))
			return jsonToolResult(res, false)
		}
		if err := writeZipExclusive(args.OutputZip, proj); err != nil {
			res.Status = "blocked"
			res.RequiresAuthorization = false
			res.Logs = append(res.Logs, fmt.Sprintf("Failed to write static ZIP %q: %v", args.OutputZip, err))
			res.NextSteps = append(res.NextSteps, "Choose a new, non-existent outputZip path in a writable directory.")
			return jsonToolResult(res, true)
		}
		if err := verifyCreatedArtifact(args.OutputZip); err != nil {
			_ = os.Remove(args.OutputZip)
			res.Status = "blocked"
			res.RequiresAuthorization = false
			res.Logs = append(res.Logs, fmt.Sprintf("Created static ZIP verification failed for %q: %v", args.OutputZip, err))
			res.NextSteps = append(res.NextSteps, "Choose a writable directory for outputZip and retry.")
			return jsonToolResult(res, true)
		}
		res.Status = "artifact_created"
		res.RequiresAuthorization = false
		res.ArtifactPaths = []string{args.OutputZip}
		res.Logs = append(res.Logs, fmt.Sprintf("Wrote clean static ZIP to %s (exclusive create, verified non-empty and readable)", args.OutputZip))
		res.NextSteps = append(res.NextSteps, "Extract the ZIP contents (with index.html at root) and upload them to your chosen static host.")
		return jsonToolResult(res, false)

	case targetOfflineHTML:
		if strings.TrimSpace(args.OutputHTML) == "" {
			res.Status = "ready_to_package"
			res.RequiresAuthorization = false
			res.ArtifactPaths = []string{}
			res.Logs = append(res.Logs, "Preflight passed; outputHtml was not specified so no offline HTML file was written yet.")
			res.NextSteps = append(res.NextSteps, fmt.Sprintf("Call bundle_offline_html, call deploy_site with outputHtml, or run: pocketdeploy bundle-html --strict -o app.html %q", args.SitePath))
			if compat.Status == "degraded" {
				res.NextSteps = append(res.NextSteps, "Review the reported compatibility warnings before distributing an offline single-file HTML export.")
			}
			return jsonToolResult(res, false)
		}
		htmlBytes, report, buildErr := proj.WriteSingleFile(bundle.SingleFileOptions{Strict: true})
		if buildErr != nil {
			res.Status = "blocked"
			res.RequiresAuthorization = false
			res.Logs = append(res.Logs, fmt.Sprintf("Strict offline HTML export failed: %v", buildErr))
			res.NextSteps = append(res.NextSteps, "Resolve the offline compatibility issues, call bundle_offline_html with strict=false if degraded output is acceptable, or use target=\"static-zip\" for a clean hosted ZIP.")
			return jsonToolResult(res, true)
		}
		if err := writeExclusive(args.OutputHTML, htmlBytes); err != nil {
			res.Status = "blocked"
			res.RequiresAuthorization = false
			res.Logs = append(res.Logs, fmt.Sprintf("Failed to write offline HTML %q: %v", args.OutputHTML, err))
			res.NextSteps = append(res.NextSteps, "Choose a new, non-existent outputHtml path in a writable directory.")
			return jsonToolResult(res, true)
		}
		if err := verifyCreatedArtifact(args.OutputHTML); err != nil {
			_ = os.Remove(args.OutputHTML)
			res.Status = "blocked"
			res.RequiresAuthorization = false
			res.Logs = append(res.Logs, fmt.Sprintf("Created offline HTML verification failed for %q: %v", args.OutputHTML, err))
			res.NextSteps = append(res.NextSteps, "Choose a writable directory for outputHtml and retry.")
			return jsonToolResult(res, true)
		}
		res.Status = "artifact_created"
		res.RequiresAuthorization = false
		res.ArtifactPaths = []string{args.OutputHTML}
		res.Logs = append(res.Logs, fmt.Sprintf("Wrote strict offline HTML to %s (%d bytes, exclusive create, verified non-empty and readable)", args.OutputHTML, report.OutputBytes))
		res.NextSteps = append(res.NextSteps, "Open the generated HTML file directly in a browser with networking disabled to verify offline behavior.")
		return jsonToolResult(res, false)

	case targetFirebaseHosting, targetCloudRun:
		if strings.TrimSpace(args.OutputZip) != "" {
			if err := writeZipExclusive(args.OutputZip, proj); err != nil {
				res.Status = "blocked"
				res.RequiresAuthorization = !args.Authorized
				res.Logs = append(res.Logs, fmt.Sprintf("Failed to write static ZIP %q: %v", args.OutputZip, err))
				res.NextSteps = append(res.NextSteps, "Choose a new, non-existent outputZip path in a writable directory.")
				return jsonToolResult(res, true)
			}
			if err := verifyCreatedArtifact(args.OutputZip); err != nil {
				_ = os.Remove(args.OutputZip)
				res.Status = "blocked"
				res.RequiresAuthorization = !args.Authorized
				res.Logs = append(res.Logs, fmt.Sprintf("Created static ZIP verification failed for %q: %v", args.OutputZip, err))
				res.NextSteps = append(res.NextSteps, "Choose a writable directory for outputZip and retry.")
				return jsonToolResult(res, true)
			}
			res.ArtifactPaths = append(res.ArtifactPaths, args.OutputZip)
			res.Logs = append(res.Logs, fmt.Sprintf("Wrote clean static ZIP to %s (exclusive create, no overwrite)", args.OutputZip))
		}
		if !args.Authorized {
			res.Status = "awaiting_authorization"
			res.RequiresAuthorization = true
			res.Logs = append(res.Logs, fmt.Sprintf("Target %q requires explicit user authorization; no external deployment or credential access occurred.", args.Target))
			res.NextSteps = append(res.NextSteps,
				"Obtain explicit user confirmation for the target project, environment, billing/quota impact, and secrets handling before running any cloud CLI command.",
			)
			res.NextSteps = append(res.NextSteps, cloudCLISteps(args.Target)...)
			return jsonToolResult(res, false)
		}
		res.Status = "provider_adapter_required"
		res.RequiresAuthorization = false
		res.Logs = append(res.Logs, fmt.Sprintf(
			"Explicit authorization acknowledged for %q, but no cloud provider adapter is executed by PocketDeploy MCP; zero network calls were made and no credentials were transmitted.",
			args.Target,
		))
		res.NextSteps = append(res.NextSteps, cloudCLISteps(args.Target)...)
		return jsonToolResult(res, false)

	default:
		return toolResult{}, invalidParamsErr(fmt.Errorf("unsupported target %q", args.Target))
	}
}

func cloudCLISteps(target string) []string {
	switch target {
	case targetFirebaseHosting:
		return []string{
			"Run validate_manifest to verify Google profile requirements and ensure secrets stay out of client assets.",
			"Test Auth, rules, storage, and functions locally with: firebase emulators:start",
			"Authenticate and select the approved project: firebase login && firebase use <project-id>",
			"Deploy only after user approval: firebase deploy --only hosting",
			"Verify the real URL returned by Firebase CLI on a phone over cellular data.",
		}
	case targetCloudRun:
		return []string{
			"Run validate_manifest to verify Google profile requirements and store private keys in Google Secret Manager.",
			"Confirm the approved GCP project, region, service identity, and billing/quota settings.",
			"Authenticate and select the project: gcloud auth login && gcloud config set project <project-id>",
			"Deploy only after user approval: gcloud run deploy <service-name> --source <dir> --region <region>",
			"Verify health status, logs, and the real service URL returned by Cloud Run.",
		}
	default:
		return nil
	}
}

func isCloudTarget(target string) bool {
	return target == targetFirebaseHosting || target == targetCloudRun
}

func toolDefinitions() []toolDefinition {
	return []toolDefinition{
		{
			Name:        "check_site",
			Description: "Inspect a built website folder, HTML file, or ZIP snapshot and return its deterministic fingerprint and offline compatibility report.",
			InputSchema: jsonSchema{
				Type: "object",
				Properties: map[string]schemaProperty{
					"sitePath": {
						Type:        "string",
						Description: "Path to the built website folder, HTML file, or ZIP snapshot.",
					},
					"strict": {
						Type:        "boolean",
						Description: "Set isError to true when warnings or unsupported status are reported.",
					},
				},
				Required:             []string{"sitePath"},
				AdditionalProperties: false,
			},
		},
		{
			Name:        "verify_packet",
			Description: "Verify a portable .pocketreview packet's content fingerprint against a built website snapshot.",
			InputSchema: jsonSchema{
				Type: "object",
				Properties: map[string]schemaProperty{
					"packetPath": {
						Type:        "string",
						Description: fmt.Sprintf("Path to the .pocketreview file (max %d MiB).", packet.MaxPacketBytes>>20),
					},
					"sitePath": {
						Type:        "string",
						Description: "Path to the built website folder, HTML file, or ZIP snapshot.",
					},
				},
				Required:             []string{"packetPath", "sitePath"},
				AdditionalProperties: false,
			},
		},
		{
			Name:        "bundle_offline_html",
			Description: "Export a built website snapshot as a deterministic, self-contained HTML file using exclusive creation (never overwrites existing files).",
			InputSchema: jsonSchema{
				Type: "object",
				Properties: map[string]schemaProperty{
					"sitePath": {
						Type:        "string",
						Description: "Path to the built website folder, HTML file, or ZIP snapshot.",
					},
					"outputPath": {
						Type:        "string",
						Description: "New output HTML path. Refuses to overwrite an existing file.",
					},
					"strict": {
						Type:        "boolean",
						Description: "Refuse to write HTML when compatibility warnings exist.",
					},
					"portableData": {
						Type:        "boolean",
						Description: "Include an optional local browser-storage backup helper.",
					},
				},
				Required:             []string{"sitePath", "outputPath"},
				AdditionalProperties: false,
			},
		},
		{
			Name:        "validate_manifest",
			Description: "Validate a pocketdeploy manifest and its Google profile readiness without returning environment variable values or secrets.",
			InputSchema: jsonSchema{
				Type: "object",
				Properties: map[string]schemaProperty{
					"path": {
						Type:        "string",
						Description: "Path to a pocketdeploy manifest file or project directory containing one.",
					},
					"lanIP": {
						Type:        "string",
						Description: "Optional LAN IP address to check against Google profile origins and redirects.",
					},
				},
				Required:             []string{"path"},
				AdditionalProperties: false,
			},
		},
		{
			Name:        "deploy_site",
			Description: "Run deployment preflight validation, optionally write a clean static ZIP (never overwriting), and enforce an explicit authorization gate for cloud targets. Never silently deploys or fabricates URLs.",
			InputSchema: jsonSchema{
				Type: "object",
				Properties: map[string]schemaProperty{
					"sitePath": {
						Type:        "string",
						Description: "Path to the built website folder, HTML file, or ZIP snapshot.",
					},
					"manifestPath": {
						Type:        "string",
						Description: "Optional path to a pocketdeploy manifest file or project directory.",
					},
					"outputZip": {
						Type:        "string",
						Description: "Optional new output ZIP path. Written only when preflight passes and never overwrites.",
					},
					"outputHtml": {
						Type:        "string",
						Description: "Optional new output HTML path when target is offline-html. Written strictly via exclusive creation and never overwrites.",
					},
					"target": {
						Type:        "string",
						Description: "Target artifact or cloud deployment profile (defaults to static-zip).",
						Enum:        []string{targetStaticZip, targetOfflineHTML, targetFirebaseHosting, targetCloudRun},
					},
					"authorized": {
						Type:        "boolean",
						Description: "Explicit user approval flag for cloud targets. Cloud targets still require an external provider adapter CLI and never deploy silently.",
					},
				},
				Required:             []string{"sitePath"},
				AdditionalProperties: false,
			},
		},
	}
}

func readPacketFile(path string) (*packet.Packet, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, packet.MaxPacketBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > packet.MaxPacketBytes {
		return nil, fmt.Errorf("review packet exceeds %d bytes (%d MiB)", packet.MaxPacketBytes, packet.MaxPacketBytes>>20)
	}
	return packet.Parse(data)
}

func verifyCreatedArtifact(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 {
		return fmt.Errorf("created artifact %q is empty or not a regular file", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	var buf [1]byte
	n, readErr := f.Read(buf[:])
	closeErr := f.Close()
	if readErr != nil && readErr != io.EOF {
		return readErr
	}
	if closeErr != nil {
		return closeErr
	}
	if n == 0 {
		return fmt.Errorf("created artifact %q is empty", path)
	}
	return nil
}

func writeExclusive(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

func writeZipExclusive(path string, proj *bundle.Project) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	err = proj.WriteZip(file)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

func decodeStrict(raw json.RawMessage, dst any) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return errors.New("expected a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return errors.New("unexpected trailing JSON content")
	}
	return nil
}

func validateOptionalObject(raw json.RawMessage) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	if trimmed[0] != '{' {
		return errors.New("Invalid params: expected an object")
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return errors.New("Invalid params: expected a JSON object")
	}
	return nil
}

func isValidID(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	switch raw[0] {
	case '"', '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9', 'n':
		return true
	default:
		return false
	}
}

func cloneID(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage("null")
	}
	return bytes.Clone(raw)
}

func resultResp(id json.RawMessage, result any) *rpcResponse {
	return &rpcResponse{
		JSONRPC: jsonRPCVersion,
		ID:      cloneID(id),
		Result:  result,
	}
}

func errorResp(id json.RawMessage, code int, message string) *rpcResponse {
	return &rpcResponse{
		JSONRPC: jsonRPCVersion,
		ID:      cloneID(id),
		Error: &rpcError{
			Code:    code,
			Message: message,
		},
	}
}

func invalidParamsErr(err error) *rpcError {
	return &rpcError{Code: codeInvalidParams, Message: "Invalid params: " + err.Error()}
}

func jsonToolResult(v any, isError bool) (toolResult, *rpcError) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return toolResult{}, &rpcError{Code: codeInternalError, Message: "failed to encode tool result: " + err.Error()}
	}
	return toolResult{
		Content: []contentItem{{
			Type: "text",
			Text: strings.TrimSuffix(buf.String(), "\n"),
		}},
		IsError: isError,
	}, nil
}

func errorToolResult(msg string) toolResult {
	res, rpcErr := jsonToolResult(map[string]string{"error": msg}, true)
	if rpcErr != nil {
		return toolResult{
			Content: []contentItem{{Type: "text", Text: msg}},
			IsError: true,
		}
	}
	return res
}

func writeResponse(w io.Writer, resp *rpcResponse) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(resp); err != nil {
		return err
	}
	_, err := w.Write(buf.Bytes())
	return err
}
