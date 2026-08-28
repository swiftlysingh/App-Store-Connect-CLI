package hostpolicy

import "strings"

// familyRule is a non-authoritative planning proposal used only while
// materializing the sidecar. The generated document keeps its status pending;
// request-time callers never evaluate a family rule.
type familyRule struct {
	Category          Category
	Credential        CredentialType
	Permission        string
	RiskLabels        []string
	Executor          Executor
	FileBehavior      string
	DryRun            bool
	Confirmation      bool
	Idempotency       string
	Timeout           string
	OutputLimit       string
	Redaction         string
	UnavailableReason string
	Evidence          string
}

func reviewedRule(category Category, credential CredentialType) familyRule {
	rule := familyRule{
		Category:     category,
		Credential:   credential,
		Permission:   "asc:mcp:write",
		RiskLabels:   []string{"manual_review_required"},
		Executor:     ExecutorRenderAPI,
		FileBehavior: "no_unbounded_files",
		DryRun:       true,
		Confirmation: true,
		Idempotency:  "server_plan_and_idempotency_key",
		Timeout:      "15m",
		OutputLimit:  "8MiB_success_64KiB_error",
		Redaction:    "provider_values_and_credential_material",
		Evidence:     "reviewed hosted family boundary",
	}
	switch category {
	case CategoryGroupOnly:
		rule.Credential = CredentialNone
		rule.Permission = "asc:mcp:read"
		rule.RiskLabels = []string{"R0", "group_only"}
		rule.Executor = ExecutorNone
		rule.FileBehavior = "none"
		rule.DryRun = true
		rule.Confirmation = false
		rule.Idempotency = "not_applicable"
		rule.Timeout = "1s"
		rule.OutputLimit = "64KiB"
	case CategoryRenderAPI:
		rule.Executor = ExecutorRenderAPI
	case CategoryRenderJob:
		rule.Executor = ExecutorRenderJob
		rule.FileBehavior = "bounded_artifact_only"
		rule.Timeout = "24h"
	case CategoryLocalOnly:
		rule.Credential = credential
		rule.Permission = "asc:mcp:read"
		rule.RiskLabels = []string{"manual_review_required", "local_execution"}
		rule.Executor = ExecutorMacWorker
		rule.FileBehavior = "approved_workspace_roots_only"
		rule.Timeout = "2h"
	case CategoryUnavailable:
		rule.Credential = CredentialNone
		rule.Permission = "asc:mcp:read"
		rule.RiskLabels = []string{"unavailable", "raw_request_not_exposed"}
		rule.Executor = ExecutorNone
		rule.FileBehavior = "none"
		rule.DryRun = true
		rule.Confirmation = false
		rule.Idempotency = "not_applicable"
		rule.Timeout = "1s"
		rule.OutputLimit = "64KiB"
	case CategoryHostOwnedWeb:
		rule.Credential = CredentialWebSession
		rule.Permission = "asc:mcp:write"
		rule.RiskLabels = []string{"manual_review_required", "web_session"}
		rule.Executor = ExecutorMacWorker
		rule.FileBehavior = "approved_workspace_roots_only"
		rule.Timeout = "2h"
	}
	return rule
}

// familyRules is a proposal table for the locked inventory's top-level
// families. It can make review work visible, but cannot grant execution.
var familyRules = map[string]familyRule{
	"root":                     reviewedRule(CategoryGroupOnly, CredentialNone),
	"accessibility":            reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"account":                  reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"actors":                   reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"ads":                      reviewedRule(CategoryRenderAPI, CredentialAppleAds),
	"age-rating":               reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"agreements":               reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"alternative-distribution": reviewedRule(CategoryRenderJob, CredentialASCAPI),
	"analytics":                reviewedRule(CategoryRenderJob, CredentialASCAPI),
	"android-ios-mapping":      reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"app-clips":                reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"app-events":               reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"app-setup":                reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"app-tags":                 reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"apps":                     reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"auth":                     reviewedRule(CategoryLocalOnly, CredentialNone),
	"background-assets":        reviewedRule(CategoryRenderJob, CredentialASCAPI),
	"build-bundles":            reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"build-localizations":      reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"builds":                   reviewedRule(CategoryRenderJob, CredentialASCAPI),
	"bundle-ids":               reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"capabilities":             reviewedRule(CategoryLocalOnly, CredentialNone),
	"categories":               reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"certificates":             reviewedRule(CategoryRenderAPI, CredentialSigning),
	"completion":               reviewedRule(CategoryLocalOnly, CredentialNone),
	"devices":                  reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"diff":                     reviewedRule(CategoryLocalOnly, CredentialNone),
	"distribute":               reviewedRule(CategoryRenderJob, CredentialASCAPI),
	"docs":                     reviewedRule(CategoryLocalOnly, CredentialNone),
	"doctor":                   reviewedRule(CategoryLocalOnly, CredentialNone),
	"encryption":               reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"eula":                     reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"finance":                  reviewedRule(CategoryRenderJob, CredentialASCAPI),
	"game-center":              reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"iap":                      reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"init":                     reviewedRule(CategoryLocalOnly, CredentialNone),
	"insights":                 reviewedRule(CategoryRenderJob, CredentialASCAPI),
	"install-skills":           reviewedRule(CategoryLocalOnly, CredentialNone),
	"localizations":            reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"marketplace":              reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"merchant-ids":             reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"metadata":                 reviewedRule(CategoryRenderJob, CredentialASCAPI),
	"migrate":                  reviewedRule(CategoryLocalOnly, CredentialNone),
	"nominations":              reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"notarization":             reviewedRule(CategoryRenderJob, CredentialASCAPI),
	"notify":                   reviewedRule(CategoryGroupOnly, CredentialNone),
	"optimize":                 reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"pass-type-ids":            reviewedRule(CategoryRenderAPI, CredentialSigning),
	"performance":              reviewedRule(CategoryRenderJob, CredentialASCAPI),
	"pre-orders":               reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"pricing":                  reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"product-pages":            reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"profiles":                 reviewedRule(CategoryRenderAPI, CredentialSigning),
	"publish":                  reviewedRule(CategoryRenderJob, CredentialASCAPI),
	"release":                  reviewedRule(CategoryRenderJob, CredentialASCAPI),
	"release-notes":            reviewedRule(CategoryLocalOnly, CredentialNone),
	"review":                   reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"reviews":                  reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"routing-coverage":         reviewedRule(CategoryRenderJob, CredentialASCAPI),
	"sandbox":                  reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"schema":                   reviewedRule(CategoryLocalOnly, CredentialNone),
	"screenshots":              reviewedRule(CategoryRenderJob, CredentialASCAPI),
	"search":                   reviewedRule(CategoryLocalOnly, CredentialNone),
	"signing":                  reviewedRule(CategoryLocalOnly, CredentialSigning),
	"snitch":                   reviewedRule(CategoryUnavailable, CredentialNone),
	"status":                   reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"storekit":                 reviewedRule(CategoryRenderAPI, CredentialStoreKit),
	"submit":                   reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"subscriptions":            reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"system-status":            reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"telemetry":                reviewedRule(CategoryLocalOnly, CredentialNone),
	"testflight":               reviewedRule(CategoryRenderJob, CredentialASCAPI),
	"users":                    reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"validate":                 reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"version":                  reviewedRule(CategoryLocalOnly, CredentialNone),
	"versions":                 reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"video-previews":           reviewedRule(CategoryRenderJob, CredentialASCAPI),
	"web":                      reviewedRule(CategoryHostOwnedWeb, CredentialWebSession),
	"webhooks":                 reviewedRule(CategoryRenderAPI, CredentialASCAPI),
	"workflow":                 reviewedRule(CategoryLocalOnly, CredentialNone),
	"xcode":                    reviewedRule(CategoryLocalOnly, CredentialNone),
	"xcode-cloud":              reviewedRule(CategoryRenderJob, CredentialASCAPI),
}

type exactRule struct {
	Rule   familyRule
	Reason string
}

// exactRules are proposed exceptions that cannot be safely inferred from a
// family. Keep these as complete command IDs. They still require an exact
// reviewed overlay descriptor before a host can execute them.
var exactRules = map[string]exactRule{
	"root": {
		Rule: reviewedRule(CategoryGroupOnly, CredentialNone),
	},
	"ads.api": {
		Rule: reviewedRule(CategoryGroupOnly, CredentialNone),
	},
	"ads.api.request": {
		Rule:   reviewedRule(CategoryUnavailable, CredentialNone),
		Reason: "raw Apple Ads API requests are intentionally not exposed by the hosted dispatcher",
	},
	"ads.v5.api": {
		Rule: reviewedRule(CategoryGroupOnly, CredentialNone),
	},
	"ads.v5.api.request": {
		Rule:   reviewedRule(CategoryUnavailable, CredentialNone),
		Reason: "raw deprecated Apple Ads API requests are intentionally not exposed by the hosted dispatcher",
	},
	"apps.registry": {
		Rule: reviewedRule(CategoryLocalOnly, CredentialNone),
	},
	"apps.registry.pull": {
		Rule: reviewedRule(CategoryLocalOnly, CredentialNone),
	},
	"apps.wall": {
		Rule:   reviewedRule(CategoryUnavailable, CredentialNone),
		Reason: "community Wall of Apps operations are outside the hosted ASC provider boundary",
	},
	"apps.wall.submit": {
		Rule:   reviewedRule(CategoryUnavailable, CredentialNone),
		Reason: "GitHub pull-request submission through a local CLI session is not exposed by the hosted dispatcher",
	},
	"certificates.create": {
		Rule: reviewedRule(CategoryLocalOnly, CredentialSigning),
	},
	"certificates.csr": {
		Rule: reviewedRule(CategoryLocalOnly, CredentialSigning),
	},
	"certificates.csr.generate": {
		Rule: reviewedRule(CategoryLocalOnly, CredentialSigning),
	},
	"distribute.inspect": {
		Rule: reviewedRule(CategoryLocalOnly, CredentialNone),
	},
	"distribute.plan": {
		Rule: reviewedRule(CategoryLocalOnly, CredentialNone),
	},
	"distribute.prepare": {
		Rule: reviewedRule(CategoryLocalOnly, CredentialNone),
	},
	"distribute.resume": {
		Rule: reviewedRule(CategoryLocalOnly, CredentialNone),
	},
	"distribute.status": {
		Rule: reviewedRule(CategoryLocalOnly, CredentialNone),
	},
	"distribute.verify": {
		Rule: reviewedRule(CategoryLocalOnly, CredentialNone),
	},
	"encryption.declarations.exempt-declare": {
		Rule: reviewedRule(CategoryLocalOnly, CredentialNone),
	},
	"metadata.init": {
		Rule: reviewedRule(CategoryLocalOnly, CredentialNone),
	},
	"metadata.status": {
		Rule: reviewedRule(CategoryLocalOnly, CredentialNone),
	},
	"metadata.validate": {
		Rule: reviewedRule(CategoryLocalOnly, CredentialNone),
	},
	"notify.slack": {
		Rule:   reviewedRule(CategoryUnavailable, CredentialNone),
		Reason: "arbitrary Slack webhook delivery is an unrestricted external request and is not exposed",
	},
	"signing.run": {
		Rule:   reviewedRule(CategoryUnavailable, CredentialNone),
		Reason: "ephemeral signing identity execution is local shell behavior and is not exposed by the hosted dispatcher",
	},
	"snitch": {
		Rule:   reviewedRule(CategoryUnavailable, CredentialNone),
		Reason: "local telemetry inspection is outside the hosted App Store Connect operation boundary",
	},
	"snitch.flush": {
		Rule: reviewedRule(CategoryLocalOnly, CredentialNone),
	},
	"workflow": {
		Rule: reviewedRule(CategoryGroupOnly, CredentialNone),
	},
	"workflow.run": {
		Rule:   reviewedRule(CategoryUnavailable, CredentialNone),
		Reason: "arbitrary workflow execution is not a manifest-approved hosted operation",
	},
	"webhooks.serve": {
		Rule:   reviewedRule(CategoryUnavailable, CredentialNone),
		Reason: "local webhook receiver and command execution are not exposed by the hosted dispatcher",
	},
}

func familyOf(id string) string {
	if id == "root" {
		return "root"
	}
	if index := strings.IndexByte(id, '.'); index >= 0 {
		return id[:index]
	}
	return id
}
