package api

import (
	"encoding/json"
	"net/http"
	"sync"

	"github.com/kyle-cheung/splitwithfriends/internal/auth"
)

var (
	openAPISpecOnce  sync.Once
	openAPISpecBytes []byte
)

// RegisterOpenAPIRoutes registers the public OpenAPI 3.1.0 specification endpoint on mux.
func RegisterOpenAPIRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/openapi.json", ServeOpenAPISpec)
}

// ServeOpenAPISpec serves the Receipt Club OpenAPI 3.1.0 JSON specification.
func ServeOpenAPISpec(w http.ResponseWriter, r *http.Request) {
	openAPISpecOnce.Do(func() {
		spec := buildOpenAPISpec()
		data, err := json.MarshalIndent(spec, "", "  ")
		if err != nil {
			openAPISpecBytes = []byte(`{"error":{"code":"INTERNAL_ERROR","message":"failed to marshal OpenAPI spec"}}`)
			return
		}
		openAPISpecBytes = data
	})

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(openAPISpecBytes)
}

func buildOpenAPISpec() map[string]any {
	idempotencyParamRef := map[string]any{"$ref": "#/components/parameters/IdempotencyKey"}
	errorResponse := func(desc string) map[string]any {
		return map[string]any{
			"description": desc,
			"content": map[string]any{
				"application/json": map[string]any{
					"schema": map[string]any{"$ref": "#/components/schemas/ErrorEnvelope"},
				},
			},
		}
	}
	jsonContent := func(schemaRef string) map[string]any {
		return map[string]any{
			"application/json": map[string]any{
				"schema": map[string]any{"$ref": "#/components/schemas/" + schemaRef},
			},
		}
	}
	scopedSecurity := func(scope string) []map[string]any {
		if scope == "" {
			return []map[string]any{
				{"bearerAuth": []string{}},
				{"sessionCookie": []string{}},
			}
		}
		return []map[string]any{
			{"bearerAuth": []string{scope}},
			{"sessionCookie": []string{}},
		}
	}

	return map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{
			"title":   "Receipt Club API",
			"version": "1.0.0",
			"description": "Self-hosted group expense splitting API designed for both web clients and programmatic agents. " +
				"All monetary values are represented as exact integer minor units (`*_minor`, e.g. cents for USD/CAD/EUR, whole units for 0-decimal currencies like VND/JPY/KRW/IDR/TWD). " +
				"Bearer tokens (`Authorization: Bearer swf_...`) enforce least-privilege scopes; browser sessions use the `swf_session` HttpOnly cookie with `X-CSRF-Token` on mutating requests. " +
				"Creation endpoints and the batch claims endpoint support safe retries via the `Idempotency-Key` header (replays include `X-Idempotent-Replay: true`).",
		},
		"servers": []map[string]any{
			{"url": "/", "description": "Current server origin"},
		},
		"tags": []map[string]any{
			{"name": "Auth", "description": "Authentication, session management, and user profile"},
			{"name": "Tokens", "description": "Personal API access tokens (session-only)"},
			{"name": "Groups", "description": "Expense groups and member seats"},
			{"name": "Invites", "description": "Shareable invite links and seat claiming"},
			{"name": "Expenses", "description": "Expense CRUD, restore, and bulk edits"},
			{"name": "Itemized", "description": "Live itemized expenses, line items, and per-unit member claims"},
			{"name": "Receipts", "description": "Multimodal AI receipt scanning, image access, and receipt-first workflows"},
			{"name": "SharedExpenses", "description": "Durable single-expense share links; joining through one grants the same group access as an invite"},
			{"name": "Settlements", "description": "Expense-split and balance settlements with void rollback"},
			{"name": "Balances", "description": "Per-group balances, cross-group search, and agent digests"},
			{"name": "Meta", "description": "OpenAPI schema discovery"},
		},
		"paths": map[string]any{
			"/api/v1/openapi.json": map[string]any{
				"get": map[string]any{
					"tags":        []string{"Meta"},
					"summary":     "Get OpenAPI 3.1.0 specification",
					"operationId": "getOpenAPISpec",
					"security":    []map[string]any{},
					"responses": map[string]any{
						"200": map[string]any{"description": "OpenAPI 3.1.0 JSON document"},
					},
				},
			},
			"/api/v1/auth/providers": map[string]any{
				"get": map[string]any{
					"tags":        []string{"Auth"},
					"summary":     "List enabled authentication providers",
					"operationId": "getAuthProviders",
					"security":    []map[string]any{},
					"responses": map[string]any{
						"200": map[string]any{
							"description": "Enabled authentication providers",
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": map[string]any{
										"type": "object",
										"properties": map[string]any{
											"google":             map[string]any{"type": "boolean"},
											"password":           map[string]any{"type": "boolean"},
											"email_verification": map[string]any{"type": "boolean", "description": "Whether signing up by email requires an emailed code"},
											"turnstile_site_key": map[string]any{"type": "string", "description": "Present when email signup also requires a Cloudflare Turnstile token"},
										},
										"required": []string{"google", "password", "email_verification"},
									},
								},
							},
						},
					},
				},
			},
			"/api/v1/auth/google/start": map[string]any{
				"get": map[string]any{
					"tags":        []string{"Auth"},
					"summary":     "Start Google OAuth 2.0 + OIDC (PKCE) sign-in flow",
					"operationId": "startGoogleOAuth",
					"security":    []map[string]any{},
					"parameters": []map[string]any{
						{
							"name":        "next",
							"in":          "query",
							"required":    false,
							"description": "Safe same-origin relative path to return to after Google sign-in (e.g. /join/<token> or /e/<token>)",
							"schema":      map[string]any{"type": "string"},
						},
						{
							"name":        "currency",
							"in":          "query",
							"required":    false,
							"description": "ISO 4217 default currency for a newly created account (ignored for existing accounts or unsupported codes)",
							"schema":      map[string]any{"type": "string"},
						},
					},
					"responses": map[string]any{
						"302": map[string]any{"description": "Redirect to Google authorization endpoint"},
						"429": errorResponse("Rate limited"),
						"503": errorResponse("Google OAuth is not configured"),
					},
				},
			},
			"/api/v1/auth/google/callback": map[string]any{
				"get": map[string]any{
					"tags":        []string{"Auth"},
					"summary":     "Handle Google OAuth 2.0 + OIDC callback and mint browser session",
					"operationId": "googleOAuthCallback",
					"security":    []map[string]any{},
					"responses": map[string]any{
						"302": map[string]any{"description": "Redirect back to safe next path with session cookie set (and ?welcome=1 for newly created accounts)"},
						"429": errorResponse("Rate limited"),
						"503": errorResponse("Google OAuth is not configured"),
					},
				},
			},
			"/api/v1/auth/signup": map[string]any{
				"post": map[string]any{
					"tags":        []string{"Auth"},
					"summary":     "Register a new user account",
					"operationId": "signup",
					"security":    []map[string]any{},
					"requestBody": map[string]any{
						"required": true,
						"content":  jsonContent("RegisterRequest"),
					},
					"responses": map[string]any{
						"201": map[string]any{"description": "Account created (servers that don't require an emailed code)", "content": jsonContent("AuthSessionResponse")},
						"202": map[string]any{"description": "Code emailed; no account exists until /auth/signup/verify", "content": jsonContent("SignupChallenge")},
						"400": errorResponse("Validation error, or BOT_CHECK_FAILED"),
						"409": errorResponse("Email already taken"),
						"429": errorResponse("RATE_LIMITED, or EMAIL_LIMIT_REACHED for this address"),
						"503": errorResponse("BOT_CHECK_UNAVAILABLE, EMAIL_SEND_FAILED or SIGNUP_UNAVAILABLE"),
					},
				},
			},
			"/api/v1/auth/register": map[string]any{
				"post": map[string]any{
					"tags":        []string{"Auth"},
					"summary":     "Register a new user account (alias for /signup)",
					"operationId": "register",
					"security":    []map[string]any{},
					"requestBody": map[string]any{
						"required": true,
						"content":  jsonContent("RegisterRequest"),
					},
					"responses": map[string]any{
						"201": map[string]any{"description": "Account created (servers that don't require an emailed code)", "content": jsonContent("AuthSessionResponse")},
						"202": map[string]any{"description": "Code emailed; no account exists until /auth/signup/verify", "content": jsonContent("SignupChallenge")},
						"400": errorResponse("Validation error, or BOT_CHECK_FAILED"),
						"409": errorResponse("Email already taken"),
						"429": errorResponse("RATE_LIMITED, or EMAIL_LIMIT_REACHED for this address"),
						"503": errorResponse("BOT_CHECK_UNAVAILABLE, EMAIL_SEND_FAILED or SIGNUP_UNAVAILABLE"),
					},
				},
			},
			"/api/v1/auth/signup/verify": map[string]any{
				"post": map[string]any{
					"tags":        []string{"Auth"},
					"summary":     "Finish an email signup with the emailed code",
					"operationId": "verifySignup",
					"security":    []map[string]any{},
					"requestBody": map[string]any{
						"required": true,
						"content":  jsonContent("VerifySignupRequest"),
					},
					"responses": map[string]any{
						"201": map[string]any{"description": "Account created", "content": jsonContent("AuthSessionResponse")},
						"400": errorResponse("INVALID_CODE (details.attempts_remaining) or validation error"),
						"404": errorResponse("VERIFICATION_NOT_FOUND: unknown, finished or over an hour old"),
						"409": errorResponse("Email taken since the signup started"),
						"410": errorResponse("CODE_EXPIRED: over 10 minutes old or 5 wrong tries; request a new code"),
						"429": errorResponse("Rate limited"),
						"503": errorResponse("SIGNUP_UNAVAILABLE"),
					},
				},
			},
			"/api/v1/auth/signup/resend": map[string]any{
				"post": map[string]any{
					"tags":        []string{"Auth"},
					"summary":     "Email a new signup code, replacing the previous one",
					"operationId": "resendSignupCode",
					"security":    []map[string]any{},
					"requestBody": map[string]any{
						"required": true,
						"content":  jsonContent("ResendSignupCodeRequest"),
					},
					"responses": map[string]any{
						"202": map[string]any{"description": "New code emailed", "content": jsonContent("SignupChallenge")},
						"404": errorResponse("VERIFICATION_NOT_FOUND: unknown, finished or over 50 minutes old; start again"),
						"429": errorResponse("RATE_LIMITED, RESEND_TOO_SOON or EMAIL_LIMIT_REACHED (details.retry_after_seconds)"),
						"503": errorResponse("EMAIL_SEND_FAILED or SIGNUP_UNAVAILABLE"),
					},
				},
			},
			"/api/v1/auth/login": map[string]any{
				"post": map[string]any{
					"tags":        []string{"Auth"},
					"summary":     "Log in with email and password",
					"operationId": "login",
					"security":    []map[string]any{},
					"requestBody": map[string]any{
						"required": true,
						"content":  jsonContent("LoginRequest"),
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "Authenticated", "content": jsonContent("AuthSessionResponse")},
						"401": errorResponse("Invalid credentials"),
					},
				},
			},
			"/api/v1/auth/logout": map[string]any{
				"post": map[string]any{
					"tags":        []string{"Auth"},
					"summary":     "Log out current session",
					"operationId": "logout",
					"security":    scopedSecurity(""),
					"responses": map[string]any{
						"200": map[string]any{"description": "Session ended"},
						"401": errorResponse("Authentication required"),
					},
				},
			},
			"/api/v1/auth/me": map[string]any{
				"get": map[string]any{
					"tags":        []string{"Auth"},
					"summary":     "Get current authenticated user",
					"operationId": "getMe",
					"security":    scopedSecurity(""),
					"responses": map[string]any{
						"200": map[string]any{"description": "Current user", "content": jsonContent("AuthSessionResponse")},
						"401": errorResponse("Authentication required"),
					},
				},
				"patch": map[string]any{
					"tags":        []string{"Auth"},
					"summary":     "Update current user profile and payout info",
					"operationId": "updateMe",
					"security":    scopedSecurity(""),
					"requestBody": map[string]any{
						"required": true,
						"content":  jsonContent("UpdateProfileRequest"),
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "Updated user profile"},
						"400": errorResponse("Validation error"),
						"401": errorResponse("Authentication required"),
					},
				},
			},
			"/api/v1/tokens": map[string]any{
				"get": map[string]any{
					"tags":        []string{"Tokens"},
					"summary":     "List personal API tokens (session auth only)",
					"operationId": "listAPITokens",
					"security":    []map[string]any{{"sessionCookie": []string{}}},
					"responses": map[string]any{
						"200": map[string]any{"description": "List of API tokens"},
						"403": errorResponse("Session required"),
					},
				},
				"post": map[string]any{
					"tags":        []string{"Tokens"},
					"summary":     "Create a scoped personal API token (session auth only)",
					"operationId": "createAPIToken",
					"security":    []map[string]any{{"sessionCookie": []string{}}},
					"requestBody": map[string]any{
						"required": true,
						"content":  jsonContent("CreateAPITokenRequest"),
					},
					"responses": map[string]any{
						"201": map[string]any{"description": "Created API token with one-time plaintext"},
						"400": errorResponse("Validation error"),
						"403": errorResponse("Session required"),
					},
				},
			},
			"/api/v1/tokens/{id}": map[string]any{
				"delete": map[string]any{
					"tags":        []string{"Tokens"},
					"summary":     "Revoke an API token (session auth only)",
					"operationId": "revokeAPIToken",
					"security":    []map[string]any{{"sessionCookie": []string{}}},
					"parameters": []map[string]any{
						{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "Token revoked"},
						"404": errorResponse("Token not found"),
					},
				},
			},
			"/api/v1/groups": map[string]any{
				"get": map[string]any{
					"tags":        []string{"Groups"},
					"summary":     "List groups for the authenticated user",
					"operationId": "listGroups",
					"security":    scopedSecurity(auth.ScopeReadGroups),
					"responses": map[string]any{
						"200": map[string]any{
							"description": "List of groups",
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": map[string]any{
										"type": "object",
										"properties": map[string]any{
											"groups": map[string]any{
												"type":  "array",
												"items": map[string]any{"$ref": "#/components/schemas/Group"},
											},
										},
									},
								},
							},
						},
					},
				},
				"post": map[string]any{
					"tags":        []string{"Groups"},
					"summary":     "Create a new expense group",
					"operationId": "createGroup",
					"security":    scopedSecurity(auth.ScopeManageGroups),
					"parameters":  []map[string]any{idempotencyParamRef},
					"requestBody": map[string]any{
						"required": true,
						"content":  jsonContent("CreateGroupRequest"),
					},
					"responses": map[string]any{
						"201": map[string]any{"description": "Group created", "content": jsonContent("Group")},
						"400": errorResponse("Validation error"),
					},
				},
			},
			"/api/v1/groups/{id}": map[string]any{
				"get": map[string]any{
					"tags":        []string{"Groups"},
					"summary":     "Get group details and members",
					"operationId": "getGroup",
					"security":    scopedSecurity(auth.ScopeReadGroups),
					"parameters":  []map[string]any{{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"responses": map[string]any{
						"200": map[string]any{"description": "Group details", "content": jsonContent("Group")},
						"403": errorResponse("Forbidden"),
						"404": errorResponse("Not found"),
					},
				},
				"patch": map[string]any{
					"tags":        []string{"Groups"},
					"summary":     "Update group settings",
					"operationId": "updateGroup",
					"security":    scopedSecurity(auth.ScopeManageGroups),
					"parameters":  []map[string]any{{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"requestBody": map[string]any{
						"required": true,
						"content":  jsonContent("UpdateGroupRequest"),
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "Group updated", "content": jsonContent("Group")},
						"400": errorResponse("Validation error"),
					},
				},
				"delete": map[string]any{
					"tags":        []string{"Groups"},
					"summary":     "Delete a group",
					"operationId": "deleteGroup",
					"security":    scopedSecurity(auth.ScopeManageGroups),
					"parameters":  []map[string]any{{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"responses": map[string]any{
						"204": map[string]any{"description": "Group deleted"},
					},
				},
			},
			"/api/v1/groups/{id}/snapshot": map[string]any{
				"get": map[string]any{
					"tags":        []string{"Groups"},
					"summary":     "Load group details, members, expenses, balances, and settlements from one snapshot",
					"operationId": "getGroupSnapshot",
					"security": []map[string]any{
						{"bearerAuth": []string{auth.ScopeReadGroups, auth.ScopeReadBalances}},
						{"sessionCookie": []string{}},
					},
					"parameters": []map[string]any{{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"responses": map[string]any{
						"200": map[string]any{"description": "Group snapshot", "content": jsonContent("GroupSnapshotResponse")},
						"401": errorResponse("Authentication required"),
						"403": errorResponse("Full group membership and both Bearer scopes are required"),
						"404": errorResponse("Group not found"),
					},
				},
			},
			"/api/v1/groups/{id}/archive": map[string]any{
				"put": map[string]any{
					"tags":        []string{"Groups"},
					"summary":     "Archive or unarchive a group for the authenticated member only",
					"operationId": "setGroupArchive",
					"security":    scopedSecurity(auth.ScopeManageGroups),
					"parameters":  []map[string]any{{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"requestBody": map[string]any{
						"required": true,
						"content":  jsonContent("SetGroupArchiveRequest"),
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "Updated group details for the caller", "content": jsonContent("Group")},
						"400": errorResponse("Validation error"),
						"403": errorResponse("Forbidden"),
						"404": errorResponse("Group not found"),
					},
				},
			},
			"/api/v1/groups/{id}/members": map[string]any{
				"get": map[string]any{
					"tags":        []string{"Groups"},
					"summary":     "List group members",
					"operationId": "listGroupMembers",
					"security":    scopedSecurity(auth.ScopeReadGroups),
					"parameters":  []map[string]any{{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"responses": map[string]any{
						"200": map[string]any{"description": "Group members"},
					},
				},
				"post": map[string]any{
					"tags":        []string{"Groups"},
					"summary":     "Add a placeholder member to a group (with optional historical equal-expense backfill)",
					"operationId": "addGroupMember",
					"security":    scopedSecurity(auth.ScopeManageGroups),
					"parameters": []map[string]any{
						{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
						idempotencyParamRef,
					},
					"requestBody": map[string]any{
						"required": true,
						"content":  jsonContent("AddGroupMemberRequest"),
					},
					"responses": map[string]any{
						"201": map[string]any{"description": "Member added", "content": jsonContent("AddGroupMemberResponse")},
						"400": errorResponse("Validation error"),
					},
				},
			},
			"/api/v1/groups/{id}/members/{memberId}": map[string]any{
				"patch": map[string]any{
					"tags":        []string{"Groups"},
					"summary":     "Update a group member",
					"operationId": "updateGroupMember",
					"security":    scopedSecurity(auth.ScopeManageGroups),
					"parameters": []map[string]any{
						{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
						{"name": "memberId", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "Member updated", "content": jsonContent("GroupMember")},
					},
				},
				"delete": map[string]any{
					"tags":        []string{"Groups"},
					"summary":     "Remove a group member",
					"operationId": "removeGroupMember",
					"security":    scopedSecurity(auth.ScopeManageGroups),
					"parameters": []map[string]any{
						{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
						{"name": "memberId", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
					},
					"responses": map[string]any{
						"204": map[string]any{"description": "Member removed"},
					},
				},
			},
			"/api/v1/groups/{id}/members/{memberId}/release": map[string]any{
				"post": map[string]any{
					"tags":        []string{"Groups"},
					"summary":     "Release a claimed member seat back to an unclaimed placeholder and revoke expense_only share grants",
					"operationId": "releaseGroupMemberSeat",
					"security":    scopedSecurity(auth.ScopeManageGroups),
					"parameters": []map[string]any{
						{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
						{"name": "memberId", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
						idempotencyParamRef,
					},
					"responses": map[string]any{
						"200": map[string]any{
							"description": "Seat released",
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": map[string]any{
										"type": "object",
										"properties": map[string]any{
											"released": map[string]any{"type": "boolean"},
											"members":  map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/GroupMember"}},
										},
									},
								},
							},
						},
						"403": errorResponse("Not a full group member or insufficient scope"),
						"404": errorResponse("Group or member not found"),
						"409": errorResponse("Cannot release the last claimed group owner"),
					},
				},
			},
			"/api/v1/groups/{id}/invites": map[string]any{
				"get": map[string]any{
					"tags":        []string{"Invites"},
					"summary":     "Get active group invite link and backfill-eligible expense count",
					"operationId": "getGroupInvite",
					"security":    scopedSecurity(auth.ScopeManageInvites),
					"parameters":  []map[string]any{{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"responses": map[string]any{
						"200": map[string]any{"description": "Active invite token, URL, and eligible backfill count", "content": jsonContent("InviteResponse")},
					},
				},
			},
			"/api/v1/groups/{id}/invites/rotate": map[string]any{
				"post": map[string]any{
					"tags":        []string{"Invites"},
					"summary":     "Rotate group invite link token",
					"operationId": "rotateGroupInvite",
					"security":    scopedSecurity(auth.ScopeManageInvites),
					"parameters": []map[string]any{
						{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
						idempotencyParamRef,
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "Rotated invite token, URL, and eligible backfill count", "content": jsonContent("InviteResponse")},
					},
				},
			},
			"/api/v1/join/{token}": map[string]any{
				"get": map[string]any{
					"tags":        []string{"Invites"},
					"summary":     "Preview a group invite before joining",
					"operationId": "previewInvite",
					"security":    []map[string]any{},
					"parameters":  []map[string]any{{"name": "token", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"responses": map[string]any{
						"200": map[string]any{"description": "Invite preview", "content": jsonContent("InvitePreview")},
						"404": errorResponse("Invite token invalid"),
					},
				},
				"post": map[string]any{
					"tags":        []string{"Invites"},
					"summary":     "Join a group via invite token (claiming a placeholder seat or joining as new member)",
					"operationId": "joinGroup",
					"security":    scopedSecurity(""),
					"parameters":  []map[string]any{{"name": "token", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"responses": map[string]any{
						"200": map[string]any{
							"description": "Joined group",
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": map[string]any{
										"type": "object",
										"properties": map[string]any{
											"group":                    map[string]any{"$ref": "#/components/schemas/Group"},
											"member":                   map[string]any{"$ref": "#/components/schemas/GroupMember"},
											"backfilled_expense_count": map[string]any{"type": "integer"},
										},
									},
								},
							},
						},
						"404": errorResponse("Invite token invalid"),
					},
				},
			},
			"/api/v1/groups/{id}/expenses": map[string]any{
				"get": map[string]any{
					"tags":        []string{"Expenses"},
					"summary":     "List group expenses with filters",
					"operationId": "listGroupExpenses",
					"security":    scopedSecurity(auth.ScopeReadGroups),
					"parameters": []map[string]any{
						{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
						{"name": "member_id", "in": "query", "schema": map[string]any{"type": "string"}, "description": "Filter expenses involving this member"},
						{"name": "paid_by_member_id", "in": "query", "schema": map[string]any{"type": "string"}, "description": "Filter by payer member ID (alias: paid_by)"},
						{"name": "currency", "in": "query", "schema": map[string]any{"type": "string"}, "description": "ISO 4217 currency code"},
						{"name": "from", "in": "query", "schema": map[string]any{"type": "string", "format": "date"}, "description": "Start date YYYY-MM-DD inclusive (alias: from_date)"},
						{"name": "to", "in": "query", "schema": map[string]any{"type": "string", "format": "date"}, "description": "End date YYYY-MM-DD inclusive (alias: to_date)"},
						{"name": "q", "in": "query", "schema": map[string]any{"type": "string"}, "description": "Case-insensitive title substring search"},
						{"name": "limit", "in": "query", "schema": map[string]any{"type": "integer", "minimum": 0}},
						{"name": "offset", "in": "query", "schema": map[string]any{"type": "integer", "minimum": 0}},
					},
					"responses": map[string]any{
						"200": map[string]any{
							"description": "Group expenses",
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": map[string]any{
										"type": "object",
										"properties": map[string]any{
											"expenses": map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/Expense"}},
										},
									},
								},
							},
						},
						"403": errorResponse("Not a group member"),
						"404": errorResponse("Group not found"),
					},
				},
				"post": map[string]any{
					"tags":        []string{"Expenses"},
					"summary":     "Create an expense with equal, exact, percentage, or itemized splits",
					"operationId": "createExpense",
					"security":    scopedSecurity(auth.ScopeWriteExpenses),
					"parameters": []map[string]any{
						{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
						idempotencyParamRef,
					},
					"requestBody": map[string]any{
						"required": true,
						"content":  jsonContent("CreateExpenseRequest"),
					},
					"responses": map[string]any{
						"201": map[string]any{"description": "Expense created", "content": jsonContent("Expense")},
						"400": errorResponse("Validation or split sum mismatch error"),
						"403": errorResponse("Not a group member, receipt belongs to another user, or insufficient scope"),
						"404": errorResponse("Group or receipt not found (RECEIPT_NOT_FOUND)"),
						"409": errorResponse("Idempotency conflict or receipt already attached (RECEIPT_ALREADY_ATTACHED)"),
					},
				},
			},
			"/api/v1/groups/{id}/expenses/itemized": map[string]any{
				"post": map[string]any{
					"tags":        []string{"Itemized"},
					"summary":     "Create a live itemized expense with line items and optional initial claims",
					"operationId": "createItemizedExpense",
					"security":    scopedSecurity(auth.ScopeWriteExpenses),
					"parameters": []map[string]any{
						{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
						idempotencyParamRef,
					},
					"requestBody": map[string]any{
						"required": true,
						"content":  jsonContent("CreateItemizedExpenseRequest"),
					},
					"responses": map[string]any{
						"201": map[string]any{"description": "Live itemized expense created", "content": jsonContent("ItemizedDetailResponse")},
						"400": errorResponse("Validation error"),
						"403": errorResponse("Not a group member or insufficient scope"),
						"409": errorResponse("Idempotency or receipt conflict"),
					},
				},
			},
			"/api/v1/groups/{id}/expenses/bulk": map[string]any{
				"patch": map[string]any{
					"tags":        []string{"Expenses"},
					"summary":     "Bulk-update currency, payer, or split type across selected group expenses",
					"operationId": "bulkUpdateExpenses",
					"security":    scopedSecurity(auth.ScopeWriteExpenses),
					"parameters":  []map[string]any{{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"requestBody": map[string]any{
						"required": true,
						"content":  jsonContent("BulkUpdateExpensesRequest"),
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "Updated expenses"},
						"400": errorResponse("Validation error, or a currency change that leaves an expense's paid and settle currencies different. Nothing is saved"),
						"404": errorResponse("One or more expenses not found in group"),
						"409": errorResponse("Cannot bulk change split_type on itemized expenses"),
					},
				},
				"delete": map[string]any{
					"tags":        []string{"Expenses"},
					"summary":     "Bulk soft-delete selected group expenses",
					"operationId": "bulkDeleteExpenses",
					"security":    scopedSecurity(auth.ScopeWriteExpenses),
					"parameters":  []map[string]any{{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"requestBody": map[string]any{
						"required": true,
						"content":  jsonContent("BulkDeleteExpensesRequest"),
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "Number of deleted expenses"},
						"404": errorResponse("One or more expenses not found in group"),
					},
				},
			},
			"/api/v1/groups/{id}/expenses/{expenseId}/history": map[string]any{
				"get": map[string]any{
					"tags":        []string{"Expenses"},
					"summary":     "List chronological audit history for an expense (including soft-deleted expenses)",
					"description": "Returns immutable audit events ordered newest-first by monotonic sequence number (`seq DESC`) inside a single snapshot read transaction. Supports stable cursor pagination via `before_seq`. Requires `read:groups`; Bearer tokens without `read:balances` receive redacted `split_settled` and `settlement_voided` payloads with `note`, `payment_method`, and `settlement_total_minor` omitted.",
					"operationId": "getExpenseHistory",
					"security":    scopedSecurity(auth.ScopeReadGroups),
					"parameters": []map[string]any{
						{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
						{"name": "expenseId", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
						{"name": "limit", "in": "query", "schema": map[string]any{"type": "integer", "minimum": 1, "maximum": 200, "default": 50}},
						{"name": "offset", "in": "query", "schema": map[string]any{"type": "integer", "minimum": 0, "default": 0}},
						{"name": "before_seq", "in": "query", "description": "Cursor pagination: return events with monotonic seq strictly less than this value", "schema": map[string]any{"type": "integer", "format": "int64", "minimum": 1}},
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "Paginated expense audit events (newest first by seq DESC)", "content": jsonContent("ExpenseHistoryResponse")},
						"400": errorResponse("Invalid pagination parameters"),
						"401": errorResponse("Authentication required"),
						"403": errorResponse("Not a group member or insufficient scope"),
						"404": errorResponse("Group or expense not found"),
					},
				},
			},
			"/api/v1/expenses/{id}": map[string]any{
				"get": map[string]any{
					"tags":        []string{"Expenses"},
					"summary":     "Get a single expense with splits",
					"operationId": "getExpense",
					"security":    scopedSecurity(auth.ScopeReadGroups),
					"parameters":  []map[string]any{{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"responses": map[string]any{
						"200": map[string]any{"description": "Expense details", "content": jsonContent("Expense")},
						"404": errorResponse("Expense not found"),
					},
				},
				"patch": map[string]any{
					"tags":        []string{"Expenses"},
					"summary":     "Update an expense and recompute splits",
					"operationId": "updateExpense",
					"security":    scopedSecurity(auth.ScopeWriteExpenses),
					"parameters":  []map[string]any{{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"requestBody": map[string]any{
						"required": true,
						"content":  jsonContent("UpdateExpenseRequest"),
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "Updated expense", "content": jsonContent("Expense")},
						"400": errorResponse("Validation error, an attempt to convert to or from an itemized split, or a currency change that leaves paid and settle currencies different without settle_amount_minor or fx_rate_micros (itemized: fx_rate_micros), or a new paid amount in a different currency with neither settle_amount_minor nor a stored or sent rate"),
						"404": errorResponse("Expense not found"),
					},
				},
				"delete": map[string]any{
					"tags":        []string{"Expenses"},
					"summary":     "Soft-delete an expense",
					"operationId": "deleteExpense",
					"security":    scopedSecurity(auth.ScopeWriteExpenses),
					"parameters":  []map[string]any{{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"responses": map[string]any{
						"204": map[string]any{"description": "Expense soft-deleted"},
						"404": errorResponse("Expense not found"),
					},
				},
			},
			"/api/v1/expenses/{id}/restore": map[string]any{
				"post": map[string]any{
					"tags":        []string{"Expenses"},
					"summary":     "Restore a soft-deleted expense (Undo)",
					"operationId": "restoreExpense",
					"security":    scopedSecurity(auth.ScopeWriteExpenses),
					"parameters":  []map[string]any{{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"responses": map[string]any{
						"200": map[string]any{"description": "Restored expense", "content": jsonContent("Expense")},
						"404": errorResponse("Expense not found"),
					},
				},
			},
			"/api/v1/expenses/{id}/receipt": map[string]any{
				"put": map[string]any{
					"tags":        []string{"Expenses", "Receipts"},
					"summary":     "Attach or replace a receipt photo on an expense of any split type",
					"operationId": "setExpenseReceipt",
					"security":    scopedSecurity(auth.ScopeWriteExpenses),
					"parameters":  []map[string]any{{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"requestBody": map[string]any{
						"required": true,
						"content":  jsonContent("SetExpenseReceiptRequest"),
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "Updated expense with attached receipt", "content": jsonContent("Expense")},
						"400": errorResponse("Validation error"),
						"403": errorResponse("Not a full group member or receipt belongs to another user"),
						"404": errorResponse("Expense or receipt not found"),
						"409": errorResponse("Receipt already attached (RECEIPT_ALREADY_ATTACHED) or stale expected_receipt_id (RECEIPT_CONFLICT)"),
					},
				},
				"delete": map[string]any{
					"tags":        []string{"Expenses", "Receipts"},
					"summary":     "Remove an attached receipt photo from an expense of any split type",
					"operationId": "deleteExpenseReceipt",
					"security":    scopedSecurity(auth.ScopeWriteExpenses),
					"parameters": []map[string]any{
						{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
						{"name": "expected_receipt_id", "in": "query", "required": false, "description": "Optional optimistic lock; returns 409 RECEIPT_CONFLICT unless current receipt ID matches", "schema": map[string]any{"type": "string"}},
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "Updated expense with receipt removed", "content": jsonContent("Expense")},
						"403": errorResponse("Not a full group member"),
						"404": errorResponse("Expense not found"),
						"409": errorResponse("Stale expected_receipt_id (RECEIPT_CONFLICT)"),
					},
				},
			},
			"/api/v1/receipts": map[string]any{
				"post": map[string]any{
					"tags":        []string{"Receipts"},
					"summary":     "Upload and store a receipt photo without running AI extraction or charging AI scan quotas",
					"operationId": "uploadReceipt",
					"security":    scopedSecurity(auth.ScopeWriteExpenses),
					"requestBody": map[string]any{
						"required": true,
						"content": map[string]any{
							"multipart/form-data": map[string]any{
								"schema": map[string]any{
									"type":     "object",
									"required": []string{"image"},
									"properties": map[string]any{
										"image": map[string]any{"type": "string", "format": "binary", "description": "JPEG, PNG, or WebP receipt image (max 5 MB)"},
									},
								},
							},
						},
					},
					"responses": map[string]any{
						"201": map[string]any{"description": "Receipt photo stored", "content": jsonContent("UploadReceiptResponse")},
						"400": errorResponse("Invalid image or multipart request"),
						"413": errorResponse("Receipt image exceeds maximum upload size"),
						"429": errorResponse("Rate limited"),
					},
				},
			},
			"/api/v1/receipts/{receiptId}/extract": map[string]any{
				"post": map[string]any{
					"tags":        []string{"Receipts"},
					"summary":     "Run on-demand multimodal AI extraction on a stored receipt (serves cached extraction when already extracted)",
					"operationId": "extractReceipt",
					"security":    scopedSecurity(auth.ScopeWriteExpenses),
					"parameters":  []map[string]any{{"name": "receiptId", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"requestBody": map[string]any{
						"required": false,
						"content":  jsonContent("ExtractReceiptRequest"),
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "Receipt extraction result (cached or newly extracted)", "content": jsonContent("ScanReceiptResponse")},
						"400": errorResponse("Invalid request body"),
						"403": errorResponse("Forbidden (unattached receipts are uploader-only; attached receipts require full group membership)"),
						"404": errorResponse("Receipt or expense not found"),
						"413": errorResponse("Request body or stored receipt exceeds maximum allowed size (BODY_TOO_LARGE)"),
						"429": errorResponse("Rate limited or AI scan quota exceeded"),
						"502": errorResponse("Receipt extraction provider failed"),
						"503": errorResponse("Receipt scanning is not configured"),
					},
				},
			},
			"/api/v1/receipts/scan": map[string]any{
				"post": map[string]any{
					"tags":        []string{"Receipts"},
					"summary":     "Upload a receipt image for multimodal AI extraction and deterministic reconciliation",
					"operationId": "scanReceipt",
					"security":    scopedSecurity(auth.ScopeWriteExpenses),
					"requestBody": map[string]any{
						"required": true,
						"content": map[string]any{
							"multipart/form-data": map[string]any{
								"schema": map[string]any{
									"type":     "object",
									"required": []string{"image"},
									"properties": map[string]any{
										"image":    map[string]any{"type": "string", "format": "binary", "description": "JPEG, PNG, or WebP receipt image (max 5 MB)"},
										"group_id": map[string]any{"type": "string", "description": "Optional group ID for fallback currency and access association"},
										"currency": map[string]any{"type": "string", "description": "Optional ISO 4217 fallback currency code"},
									},
								},
							},
						},
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "Receipt scanned and persisted", "content": jsonContent("ScanReceiptResponse")},
						"400": errorResponse("Invalid image or multipart request"),
						"413": errorResponse("Receipt image exceeds maximum upload size"),
						"502": errorResponse("Receipt extraction provider failed"),
						"503": errorResponse("Receipt scanning is not configured"),
					},
				},
			},
			"/api/v1/receipt-handoffs": map[string]any{
				"post": map[string]any{
					"tags":        []string{"Receipts"},
					"summary":     "Create a short-lived phone-camera handoff session (session-only)",
					"operationId": "createReceiptHandoff",
					"security":    []map[string]any{{"sessionCookie": []string{}}},
					"responses": map[string]any{
						"201": map[string]any{"description": "Phone handoff session created"},
						"403": errorResponse("Session required"),
						"429": errorResponse("Rate limited"),
					},
				},
			},
			"/api/v1/receipt-handoffs/{id}": map[string]any{
				"get": map[string]any{
					"tags":        []string{"Receipts"},
					"summary":     "Check phone-camera handoff session status (session-only)",
					"operationId": "getReceiptHandoff",
					"security":    []map[string]any{{"sessionCookie": []string{}}},
					"parameters":  []map[string]any{{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"responses": map[string]any{
						"200": map[string]any{"description": "Handoff session status"},
						"403": errorResponse("Forbidden or session required"),
						"404": errorResponse("Handoff session not found"),
					},
				},
				"delete": map[string]any{
					"tags":        []string{"Receipts"},
					"summary":     "Cancel and revoke a phone-camera handoff session (session-only)",
					"operationId": "cancelReceiptHandoff",
					"security":    []map[string]any{{"sessionCookie": []string{}}},
					"parameters":  []map[string]any{{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"responses": map[string]any{
						"204": map[string]any{"description": "Handoff session cancelled"},
						"403": errorResponse("Forbidden or session required"),
						"404": errorResponse("Handoff session not found"),
					},
				},
			},
			"/api/v1/receipt-handoffs/{id}/image": map[string]any{
				"get": map[string]any{
					"tags":        []string{"Receipts"},
					"summary":     "Download the temporary photo uploaded to a handoff session (session-only)",
					"operationId": "getReceiptHandoffImage",
					"security":    []map[string]any{{"sessionCookie": []string{}}},
					"parameters":  []map[string]any{{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"responses": map[string]any{
						"200": map[string]any{"description": "Uploaded receipt image bytes"},
						"403": errorResponse("Forbidden or session required"),
						"404": errorResponse("Handoff session or image not found"),
						"410": errorResponse("Handoff session expired"),
					},
				},
			},
			"/api/v1/scan-handoff/{token}": map[string]any{
				"get": map[string]any{
					"tags":        []string{"Receipts"},
					"summary":     "Check whether a phone-camera handoff link is active and notify desktop that phone connected",
					"operationId": "getPublicScanHandoff",
					"parameters":  []map[string]any{{"name": "token", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"responses": map[string]any{
						"200": map[string]any{"description": "Active handoff status"},
						"404": errorResponse("Handoff link not found"),
						"410": errorResponse("Handoff link expired"),
						"429": errorResponse("Rate limited"),
					},
				},
			},
			"/api/v1/scan-handoff/{token}/upload": map[string]any{
				"post": map[string]any{
					"tags":        []string{"Receipts"},
					"summary":     "Upload a single receipt image from phone to the waiting desktop handoff session",
					"operationId": "uploadPublicScanHandoff",
					"parameters":  []map[string]any{{"name": "token", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"requestBody": map[string]any{
						"required": true,
						"content": map[string]any{
							"multipart/form-data": map[string]any{
								"schema": map[string]any{
									"type":     "object",
									"required": []string{"image"},
									"properties": map[string]any{
										"image": map[string]any{"type": "string", "format": "binary", "description": "JPEG, PNG, or WebP receipt image (max 5 MB)"},
									},
								},
							},
						},
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "Receipt photo uploaded to desktop session"},
						"400": errorResponse("Invalid image or multipart request"),
						"404": errorResponse("Handoff link not found"),
						"409": errorResponse("Handoff link already used"),
						"410": errorResponse("Handoff link expired"),
						"413": errorResponse("Receipt image exceeds maximum upload size"),
						"429": errorResponse("Rate limited"),
					},
				},
			},
			"/api/v1/receipts/{receiptId}": map[string]any{
				"get": map[string]any{
					"tags":        []string{"Receipts"},
					"summary":     "Download an uploaded receipt image (strictly authorized via expense access when attached, or uploader ownership when unattached)",
					"operationId": "getReceipt",
					"security":    scopedSecurity(auth.ScopeReadGroups),
					"parameters":  []map[string]any{{"name": "receiptId", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"responses": map[string]any{
						"200": map[string]any{
							"description": "Raw receipt image bytes",
							"content": map[string]any{
								"image/jpeg": map[string]any{"schema": map[string]any{"type": "string", "format": "binary"}},
								"image/png":  map[string]any{"schema": map[string]any{"type": "string", "format": "binary"}},
								"image/webp": map[string]any{"schema": map[string]any{"type": "string", "format": "binary"}},
							},
						},
						"403": errorResponse("Forbidden"),
						"404": errorResponse("Receipt not found"),
					},
				},
			},
			"/api/v1/receipts/{receiptId}/image": map[string]any{
				"get": map[string]any{
					"tags":        []string{"Receipts"},
					"summary":     "Download an uploaded receipt image (alias of /api/v1/receipts/{receiptId})",
					"operationId": "getReceiptImage",
					"security":    scopedSecurity(auth.ScopeReadGroups),
					"parameters":  []map[string]any{{"name": "receiptId", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"responses": map[string]any{
						"200": map[string]any{
							"description": "Raw receipt image bytes",
							"content": map[string]any{
								"image/jpeg": map[string]any{"schema": map[string]any{"type": "string", "format": "binary"}},
								"image/png":  map[string]any{"schema": map[string]any{"type": "string", "format": "binary"}},
								"image/webp": map[string]any{"schema": map[string]any{"type": "string", "format": "binary"}},
							},
						},
						"403": errorResponse("Forbidden"),
						"404": errorResponse("Receipt not found"),
					},
				},
			},
			"/api/v1/receipts/create-expense": map[string]any{
				"post": map[string]any{
					"tags":        []string{"Receipts"},
					"summary":     "Receipt-First workflow: create a live itemized expense, optionally auto-creating a group and durable share token",
					"description": "Requires write:expenses. When group_id is omitted (auto-creating a new group), Bearer API tokens must also hold the manage:groups scope. With create_share_token: true they must also hold manage:invites, because a share link lets people join the group; this also applies to replays that would return a share token.",
					"operationId": "createReceiptFirstExpense",
					"security":    scopedSecurity(auth.ScopeWriteExpenses),
					"parameters":  []map[string]any{idempotencyParamRef},
					"requestBody": map[string]any{
						"required": true,
						"content":  jsonContent("CreateReceiptFirstExpenseRequest"),
					},
					"responses": map[string]any{
						"201": map[string]any{"description": "Live itemized expense (and optional group/share token) created", "content": jsonContent("CreateReceiptFirstExpenseResponse")},
						"400": errorResponse("Validation error"),
						"403": errorResponse("Forbidden, or missing manage:groups scope when auto-creating a group or manage:invites scope with create_share_token"),
						"409": errorResponse("Receipt already attached"),
					},
				},
			},
			"/api/v1/expenses/{id}/itemized": map[string]any{
				"get": map[string]any{
					"tags":        []string{"Itemized"},
					"summary":     "Get live itemized expense detail, items, per-unit claims, members, and compiled summary",
					"operationId": "getItemizedExpense",
					"security":    scopedSecurity(auth.ScopeReadGroups),
					"parameters":  []map[string]any{{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"responses": map[string]any{
						"200": map[string]any{"description": "Live itemized expense detail", "content": jsonContent("ItemizedDetailResponse")},
						"400": errorResponse("Not an itemized expense"),
						"403": errorResponse("Forbidden"),
						"404": errorResponse("Expense not found"),
					},
				},
				"patch": map[string]any{
					"tags":        []string{"Itemized"},
					"summary":     "Update metadata, extra charges, and/or replace items on a live itemized expense",
					"operationId": "updateItemizedExpense",
					"security":    scopedSecurity(auth.ScopeWriteExpenses),
					"parameters":  []map[string]any{{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"requestBody": map[string]any{
						"required": true,
						"content":  jsonContent("UpdateItemizedExpenseRequest"),
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "Updated itemized detail", "content": jsonContent("ItemizedDetailResponse")},
						"400": errorResponse("Validation error"),
						"403": errorResponse("Not a full group member"),
						"409": errorResponse("Active settlement conflict"),
					},
				},
			},
			"/api/v1/expenses/{id}/items": map[string]any{
				"post": map[string]any{
					"tags":        []string{"Itemized"},
					"summary":     "Add a line item to a live itemized expense",
					"operationId": "addExpenseItem",
					"security":    scopedSecurity(auth.ScopeWriteExpenses),
					"parameters": []map[string]any{
						{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
						idempotencyParamRef,
					},
					"requestBody": map[string]any{
						"required": true,
						"content":  jsonContent("AddExpenseItemRequest"),
					},
					"responses": map[string]any{
						"201": map[string]any{"description": "Line item created with updated itemized detail", "content": jsonContent("ItemizedItemMutationResponse")},
						"400": errorResponse("Validation error"),
						"409": errorResponse("Active settlement conflict"),
					},
				},
			},
			"/api/v1/expenses/{id}/items/{itemId}": map[string]any{
				"patch": map[string]any{
					"tags":        []string{"Itemized"},
					"summary":     "Update a line item on a live itemized expense",
					"operationId": "updateExpenseItem",
					"security":    scopedSecurity(auth.ScopeWriteExpenses),
					"parameters": []map[string]any{
						{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
						{"name": "itemId", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
					},
					"requestBody": map[string]any{
						"required": true,
						"content":  jsonContent("UpdateItemRequest"),
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "Line item updated with updated itemized detail", "content": jsonContent("ItemizedItemMutationResponse")},
						"404": errorResponse("Item not found"),
						"409": errorResponse("Active settlement conflict"),
					},
				},
				"delete": map[string]any{
					"tags":        []string{"Itemized"},
					"summary":     "Delete a line item from a live itemized expense",
					"operationId": "deleteExpenseItem",
					"security":    scopedSecurity(auth.ScopeWriteExpenses),
					"parameters": []map[string]any{
						{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
						{"name": "itemId", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "Updated itemized detail", "content": jsonContent("ItemizedDetailResponse")},
						"404": errorResponse("Item not found"),
						"409": errorResponse("Active settlement conflict"),
					},
				},
			},
			"/api/v1/expenses/{id}/items/{itemId}/claims": map[string]any{
				"put": map[string]any{
					"tags":        []string{"Itemized"},
					"summary":     "Toggle a single member claim or batch-replace claimants on an item or specific unit",
					"operationId": "setItemClaims",
					"security":    scopedSecurity(auth.ScopeWriteExpenses),
					"parameters": []map[string]any{
						{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
						{"name": "itemId", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
					},
					"requestBody": map[string]any{
						"required": true,
						"content":  jsonContent("SetItemClaimsRequest"),
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "Updated itemized detail", "content": jsonContent("ItemizedDetailResponse")},
						"400": errorResponse("Validation error"),
						"403": errorResponse("Forbidden (e.g., guest editing another member or using batch mode)"),
						"404": errorResponse("Expense or item not found"),
						"409": errorResponse("Active settlement conflict"),
					},
				},
			},
			"/api/v1/expenses/{id}/claims": map[string]any{
				"put": map[string]any{
					"tags":        []string{"Itemized"},
					"summary":     "Save item claims atomically in one batch",
					"operationId": "setExpenseClaims",
					"security":    scopedSecurity(auth.ScopeWriteExpenses),
					"parameters": []map[string]any{
						{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
						idempotencyParamRef,
					},
					"requestBody": map[string]any{
						"required": true,
						"content":  jsonContent("SetExpenseClaimsRequest"),
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "Updated itemized detail", "content": jsonContent("ItemizedDetailResponse")},
						"400": errorResponse("Validation error"),
						"403": errorResponse("Expense access denied or guest attempted to edit another member's claims"),
						"404": errorResponse("Expense or item not found"),
						"409": errorResponse("Idempotency conflict"),
					},
				},
			},
			"/api/v1/expenses/{id}/share-link": map[string]any{
				"post": map[string]any{
					"tags":        []string{"SharedExpenses"},
					"summary":     "Get or lazily create (or rotate when reset=true) the durable share link for an itemized expense. Rotating stops the old link working but does not remove anyone who already joined the group through it",
					"description": "A share link lets people join the group, so Bearer API tokens need manage:invites in addition to write:expenses.",
					"operationId": "getOrCreateExpenseShareLink",
					"security": []map[string]any{
						{"bearerAuth": []string{auth.ScopeWriteExpenses, auth.ScopeManageInvites}},
						{"sessionCookie": []string{}},
					},
					"parameters": []map[string]any{
						{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
						idempotencyParamRef,
					},
					"requestBody": map[string]any{
						"required": false,
						"content":  jsonContent("ShareLinkRequest"),
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "Durable share link", "content": jsonContent("ShareLinkResponse")},
						"400": errorResponse("Not an itemized expense"),
						"403": errorResponse("Not a full group member, or missing write:expenses or manage:invites scope"),
						"404": errorResponse("Expense not found"),
					},
				},
			},
			"/api/v1/shared/{token}": map[string]any{
				"get": map[string]any{
					"tags":        []string{"SharedExpenses"},
					"summary":     "Get public or authenticated preview of a shared itemized expense. Anonymous callers see only this expense plus the names of unclaimed seats they can pick",
					"operationId": "getSharedExpense",
					"security":    []map[string]any{},
					"parameters":  []map[string]any{{"name": "token", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"responses": map[string]any{
						"200": map[string]any{"description": "Shared itemized expense view", "content": jsonContent("SharedExpenseResponse")},
						"404": errorResponse("Shared expense not found"),
					},
				},
			},
			"/api/v1/shared/{token}/join": map[string]any{
				"post": map[string]any{
					"tags":        []string{"SharedExpenses"},
					"summary":     "Join the expense's group with full access (access_scope=group), as an invite does, by claiming any unclaimed seat or as a new member (session-only). Existing full members are unchanged; a legacy expense_only guest is upgraded in place, or merged into the picked seat",
					"operationId": "joinSharedExpense",
					"security":    []map[string]any{{"sessionCookie": []string{}}},
					"parameters":  []map[string]any{{"name": "token", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"requestBody": map[string]any{
						"required": false,
						"content":  jsonContent("JoinSharedExpenseRequest"),
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "Joined shared expense view", "content": jsonContent("SharedExpenseResponse")},
						"403": errorResponse("Session required"),
						"404": errorResponse("Shared expense not found"),
						"409": errorResponse("Seat already claimed (SEAT_ALREADY_CLAIMED) or a legacy guest seat cannot be merged into the picked seat (SEAT_MERGE_CONFLICT)"),
					},
				},
			},
			"/api/v1/groups/{id}/settlements": map[string]any{
				"get": map[string]any{
					"tags":        []string{"Settlements"},
					"summary":     "List non-voided group settlements",
					"operationId": "listGroupSettlements",
					"security":    scopedSecurity(auth.ScopeReadBalances),
					"parameters": []map[string]any{
						{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
						{"name": "include_voided", "in": "query", "schema": map[string]any{"type": "boolean"}},
					},
					"responses": map[string]any{
						"200": map[string]any{
							"description": "Group settlements",
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": map[string]any{
										"type": "object",
										"properties": map[string]any{
											"settlements": map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/Settlement"}},
										},
									},
								},
							},
						},
					},
				},
				"post": map[string]any{
					"tags":        []string{"Settlements"},
					"summary":     "Record a payment, either for one expense or toward the overall balance",
					"operationId": "createSettlement",
					"security":    scopedSecurity(auth.ScopeWriteSettlements),
					"parameters": []map[string]any{
						{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
						idempotencyParamRef,
					},
					"requestBody": map[string]any{
						"required": true,
						"content":  jsonContent("CreateSettlementRequest"),
					},
					"responses": map[string]any{
						"201": map[string]any{"description": "Settlement recorded", "content": jsonContent("Settlement")},
						"400": errorResponse("Validation error"),
						"404": errorResponse("Expense not found in this group, or the sender is not part of it"),
						"409": errorResponse("Nothing left to pay, amount over the limit, or idempotency conflict"),
					},
				},
			},
			"/api/v1/settlements/{id}/void": map[string]any{
				"post": map[string]any{
					"tags":        []string{"Settlements"},
					"summary":     "Undo a payment; balances and paid_minor stop counting it",
					"operationId": "voidSettlement",
					"security":    scopedSecurity(auth.ScopeWriteSettlements),
					"parameters":  []map[string]any{{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"responses": map[string]any{
						"200": map[string]any{"description": "Voided settlement", "content": jsonContent("Settlement")},
						"404": errorResponse("Settlement not found"),
						"409": errorResponse("Settlement already voided"),
					},
				},
			},
			"/api/v1/settlements/{id}": map[string]any{
				"delete": map[string]any{
					"tags":        []string{"Settlements"},
					"summary":     "Void a settlement (alias for POST /settlements/{id}/void)",
					"operationId": "deleteSettlement",
					"security":    scopedSecurity(auth.ScopeWriteSettlements),
					"parameters":  []map[string]any{{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"responses": map[string]any{
						"200": map[string]any{"description": "Voided settlement", "content": jsonContent("Settlement")},
						"404": errorResponse("Settlement not found"),
						"409": errorResponse("Settlement already voided"),
					},
				},
			},
			"/api/v1/groups/{id}/balances": map[string]any{
				"get": map[string]any{
					"tags":        []string{"Balances"},
					"summary":     "Compute per-currency member net balances, suggested transfers, and unified default-currency FX summary",
					"operationId": "getGroupBalances",
					"security":    scopedSecurity(auth.ScopeReadBalances),
					"parameters":  []map[string]any{{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"responses": map[string]any{
						"200": map[string]any{"description": "Group balances", "content": jsonContent("GroupBalancesResponse")},
						"403": errorResponse("Not a group member"),
						"404": errorResponse("Group not found"),
					},
				},
			},
			"/api/v1/balances/search": map[string]any{
				"get": map[string]any{
					"tags":        []string{"Balances"},
					"summary":     "Search who owes what across all groups the caller belongs to",
					"operationId": "searchBalances",
					"security":    scopedSecurity(auth.ScopeReadBalances),
					"parameters": []map[string]any{
						{"name": "member", "in": "query", "schema": map[string]any{"type": "string"}, "description": "Case-insensitive member display_name substring or exact member_id"},
						{"name": "group_id", "in": "query", "schema": map[string]any{"type": "string"}, "description": "Filter by exact group ID"},
						{"name": "group", "in": "query", "schema": map[string]any{"type": "string"}, "description": "Filter by group ID or case-insensitive group name substring"},
						{"name": "currency", "in": "query", "schema": map[string]any{"type": "string"}, "description": "ISO 4217 currency code"},
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "Matching balances and itemized splits", "content": jsonContent("BalanceSearchResponse")},
					},
				},
			},
			"/api/v1/groups/{id}/digest": map[string]any{
				"get": map[string]any{
					"tags":        []string{"Balances"},
					"summary":     "Compact agent summary of who owes whom, unclaimed seats, and recent activity",
					"operationId": "getGroupDigest",
					"security":    scopedSecurity(auth.ScopeReadBalances),
					"parameters":  []map[string]any{{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"responses": map[string]any{
						"200": map[string]any{"description": "Group digest", "content": jsonContent("GroupDigestResponse")},
						"403": errorResponse("Not a group member"),
						"404": errorResponse("Group not found"),
					},
				},
			},
		},
		"components": map[string]any{
			"securitySchemes": map[string]any{
				"bearerAuth": map[string]any{
					"type":         "http",
					"scheme":       "bearer",
					"bearerFormat": "swf_<token>",
					"description": "Personal API access token created in Settings. Supported scopes: " +
						"read:groups, read:balances, write:expenses, write:settlements, manage:invites, manage:groups.",
				},
				"sessionCookie": map[string]any{
					"type":        "apiKey",
					"in":          "cookie",
					"name":        SessionCookieName,
					"description": "Browser session HttpOnly cookie. Mutating requests also require the X-CSRF-Token header.",
				},
			},
			"parameters": map[string]any{
				"IdempotencyKey": map[string]any{
					"name":        IdempotencyKeyHeader,
					"in":          "header",
					"required":    false,
					"description": "Client-generated idempotency key (up to 256 chars) for safely retrying this request. Replayed responses include X-Idempotent-Replay: true.",
					"schema":      map[string]any{"type": "string", "maxLength": 256},
				},
			},
			"schemas": map[string]any{
				"ErrorEnvelope": map[string]any{
					"type":     "object",
					"required": []string{"error"},
					"properties": map[string]any{
						"error": map[string]any{
							"type":     "object",
							"required": []string{"code", "message"},
							"properties": map[string]any{
								"code":    map[string]any{"type": "string", "example": "SPLIT_SUM_MISMATCH"},
								"message": map[string]any{"type": "string"},
								"details": map[string]any{"type": "object", "additionalProperties": true},
							},
						},
					},
				},
				"Money": map[string]any{
					"type":        "object",
					"description": "Exact integer minor-unit monetary amount with ISO 4217 currency code and formatted display string.",
					"required":    []string{"amount_minor", "currency", "formatted"},
					"properties": map[string]any{
						"amount_minor": map[string]any{"type": "integer", "format": "int64", "example": 12500},
						"currency":     map[string]any{"type": "string", "example": "CAD"},
						"formatted":    map[string]any{"type": "string", "example": "CA$125.00"},
					},
				},
				"RegisterRequest": map[string]any{
					"type":     "object",
					"required": []string{"name", "email", "password"},
					"properties": map[string]any{
						"name":             map[string]any{"type": "string"},
						"email":            map[string]any{"type": "string", "format": "email"},
						"password":         map[string]any{"type": "string", "minLength": 6},
						"payment_method":   map[string]any{"type": "string", "enum": []string{"", "etransfer", "venmo", "zelle", "cashapp", "cash"}},
						"payment_handle":   map[string]any{"type": "string"},
						"default_currency": map[string]any{"type": "string", "description": "ISO 4217 code used to prefill new groups. If omitted, inferred from the Accept-Language region (e.g. fr-CA -> CAD), else USD."},
						"turnstile_token":  map[string]any{"type": "string", "description": "Single-use Turnstile token (action \"signup\"). Required when /auth/providers returns turnstile_site_key."},
					},
				},
				"SignupChallenge": map[string]any{
					"type":     "object",
					"required": []string{"verification_id", "email", "expires_at", "resend_at"},
					"properties": map[string]any{
						"verification_id": map[string]any{"type": "string", "description": "Secret handle for this signup. The code works only with it."},
						"email":           map[string]any{"type": "string", "format": "email"},
						"expires_at":      map[string]any{"type": "string", "format": "date-time"},
						"resend_at":       map[string]any{"type": "string", "format": "date-time"},
					},
				},
				"VerifySignupRequest": map[string]any{
					"type":     "object",
					"required": []string{"verification_id", "code"},
					"properties": map[string]any{
						"verification_id": map[string]any{"type": "string"},
						"code":            map[string]any{"type": "string", "description": "6 digits; spaces and dashes are ignored"},
					},
				},
				"ResendSignupCodeRequest": map[string]any{
					"type":       "object",
					"required":   []string{"verification_id"},
					"properties": map[string]any{"verification_id": map[string]any{"type": "string"}},
				},
				"LoginRequest": map[string]any{
					"type":     "object",
					"required": []string{"email", "password"},
					"properties": map[string]any{
						"email":    map[string]any{"type": "string", "format": "email"},
						"password": map[string]any{"type": "string"},
					},
				},
				"UpdateProfileRequest": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"name":             map[string]any{"type": "string"},
						"payment_method":   map[string]any{"type": "string", "enum": []string{"", "etransfer", "venmo", "zelle", "cashapp", "cash"}},
						"payment_handle":   map[string]any{"type": "string"},
						"default_currency": map[string]any{"type": "string", "description": "Supported ISO 4217 code"},
					},
				},
				"AuthSessionResponse": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"user":       map[string]any{"$ref": "#/components/schemas/User"},
						"csrf_token": map[string]any{"type": "string"},
					},
				},
				"CreateAPITokenRequest": map[string]any{
					"type":     "object",
					"required": []string{"name", "scopes"},
					"properties": map[string]any{
						"name": map[string]any{"type": "string"},
						"scopes": map[string]any{
							"type":  "array",
							"items": map[string]any{"type": "string", "enum": auth.AllScopes},
						},
					},
				},
				"User": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id":               map[string]any{"type": "string"},
						"name":             map[string]any{"type": "string"},
						"email":            map[string]any{"type": "string"},
						"payment_method":   map[string]any{"type": "string"},
						"payment_handle":   map[string]any{"type": "string"},
						"default_currency": map[string]any{"type": "string", "description": "ISO 4217 code that prefills groups this user creates"},
						"created_at":       map[string]any{"type": "string", "format": "date-time"},
					},
				},
				"Group": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id":                      map[string]any{"type": "string"},
						"name":                    map[string]any{"type": "string"},
						"emoji":                   map[string]any{"type": "string", "description": "Optional group emoji (empty string means auto-inferred on client)"},
						"default_currency":        map[string]any{"type": "string"},
						"available_currencies":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"default_split_type":      map[string]any{"type": "string", "enum": []string{"equal", "exact", "percentage"}},
						"created_by":              map[string]any{"type": "string"},
						"created_at":              map[string]any{"type": "string", "format": "date-time"},
						"status":                  map[string]any{"type": "string", "enum": []string{"active", "archived"}, "description": "Caller's personal group status (explicit choice wins; otherwise archived after 45 quiet days)"},
						"last_activity_at":        map[string]any{"type": "string", "format": "date-time", "description": "Timestamp of the newest expense added (including soft-deleted expenses), or group creation if none"},
						"members":                 map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/GroupMember"}},
						"total_spend_by_currency": map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "integer", "format": "int64"}},
					},
				},
				"CreateGroupRequest": map[string]any{
					"type":     "object",
					"required": []string{"name"},
					"properties": map[string]any{
						"name":                 map[string]any{"type": "string"},
						"emoji":                map[string]any{"type": "string", "description": "Optional group emoji (max 8 runes / 32 bytes, no control characters; empty means auto-inferred)"},
						"default_currency":     map[string]any{"type": "string", "default": "USD"},
						"available_currencies": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"default_split_type":   map[string]any{"type": "string", "enum": []string{"equal", "exact", "percentage"}, "default": "equal"},
						"initial_members":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"initial_member_names": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					},
				},
				"UpdateGroupRequest": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"name":                 map[string]any{"type": "string"},
						"emoji":                map[string]any{"type": "string", "description": "Optional group emoji (set to empty string to reset to client auto-inference)"},
						"default_currency":     map[string]any{"type": "string"},
						"available_currencies": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"default_split_type":   map[string]any{"type": "string", "enum": []string{"equal", "exact", "percentage"}},
					},
				},
				"SetGroupArchiveRequest": map[string]any{
					"type":     "object",
					"required": []string{"archived"},
					"properties": map[string]any{
						"archived": map[string]any{"type": "boolean", "description": "Personal archive preference for the authenticated member"},
					},
				},
				"InvitePreview": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"group_id":                        map[string]any{"type": "string"},
						"group_name":                      map[string]any{"type": "string"},
						"emoji":                           map[string]any{"type": "string", "description": "Optional persisted group emoji (empty string means auto-inferred on client)"},
						"default_currency":                map[string]any{"type": "string"},
						"available_currencies":            map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"member_count":                    map[string]any{"type": "integer", "minimum": 0},
						"unclaimed_members":               map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/GroupMember"}},
						"backfill_eligible_expense_count": map[string]any{"type": "integer", "minimum": 0},
						"backfill_eligible_count":         map[string]any{"type": "integer", "minimum": 0},
						"already_member":                  map[string]any{"type": "boolean"},
						"current_member_id":               map[string]any{"type": "string"},
						"existing_guest_member_id":        map[string]any{"type": []string{"string", "null"}},
					},
				},
				"GroupMember": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id":             map[string]any{"type": "string"},
						"group_id":       map[string]any{"type": "string"},
						"user_id":        map[string]any{"type": []string{"string", "null"}},
						"display_name":   map[string]any{"type": "string"},
						"role":           map[string]any{"type": "string", "enum": []string{"owner", "member"}},
						"access_scope":   map[string]any{"type": "string", "enum": []string{"group", "expense_only"}},
						"payment_method": map[string]any{"type": "string"},
						"payment_handle": map[string]any{"type": "string"},
						"joined_at":      map[string]any{"type": "string", "format": "date-time"},
						"claimed_at":     map[string]any{"type": []string{"string", "null"}, "format": "date-time"},
					},
				},
				"AddGroupMemberRequest": map[string]any{
					"type":     "object",
					"required": []string{"display_name"},
					"properties": map[string]any{
						"display_name":                     map[string]any{"type": "string"},
						"backfill_historical":              map[string]any{"type": "boolean", "default": false, "description": "If true, retroactively add this member to all_group equal expenses that nobody has made a payment for"},
						"add_to_historical_equal_expenses": map[string]any{"type": "boolean", "default": false, "description": "Alias for backfill_historical"},
					},
				},
				"AddGroupMemberResponse": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id":                       map[string]any{"type": "string"},
						"group_id":                 map[string]any{"type": "string"},
						"user_id":                  map[string]any{"type": []string{"string", "null"}},
						"display_name":             map[string]any{"type": "string"},
						"role":                     map[string]any{"type": "string", "enum": []string{"owner", "member"}},
						"access_scope":             map[string]any{"type": "string", "enum": []string{"group", "expense_only"}},
						"payment_method":           map[string]any{"type": "string"},
						"payment_handle":           map[string]any{"type": "string"},
						"joined_at":                map[string]any{"type": "string", "format": "date-time"},
						"claimed_at":               map[string]any{"type": []string{"string", "null"}, "format": "date-time"},
						"backfilled_expense_count": map[string]any{"type": "integer", "minimum": 0},
					},
				},
				"InviteResponse": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"group_id":                        map[string]any{"type": "string"},
						"invite_token":                    map[string]any{"type": "string"},
						"invite_url":                      map[string]any{"type": "string"},
						"backfill_eligible_expense_count": map[string]any{"type": "integer", "minimum": 0},
					},
				},
				"ExpenseSplit": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"expense_id":        map[string]any{"type": "string"},
						"member_id":         map[string]any{"type": "string"},
						"member_name":       map[string]any{"type": "string"},
						"share_minor":       map[string]any{"type": "integer", "format": "int64"},
						"input_value_minor": map[string]any{"type": []string{"integer", "null"}, "format": "int64"},
						"paid_minor":        map[string]any{"type": "integer", "format": "int64", "description": "Sum of active payments this member made to the current payer for this expense. Informational: 0 does not mean the member owes money; see balances."},
					},
				},
				"Expense": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id":                   map[string]any{"type": "string"},
						"group_id":             map[string]any{"type": "string"},
						"title":                map[string]any{"type": "string"},
						"paid_currency":        map[string]any{"type": "string"},
						"paid_amount_minor":    map[string]any{"type": "integer", "format": "int64"},
						"settle_currency":      map[string]any{"type": "string"},
						"settle_amount_minor":  map[string]any{"type": "integer", "format": "int64"},
						"fx_rate_micros":       map[string]any{"type": []string{"integer", "null"}, "format": "int64"},
						"fx_source":            map[string]any{"type": []string{"string", "null"}, "enum": []any{"manual", "auto", nil}},
						"paid_by_member_id":    map[string]any{"type": "string"},
						"split_type":           map[string]any{"type": "string", "enum": []string{"equal", "exact", "percentage", "itemized"}},
						"split_scope":          map[string]any{"type": "string", "enum": []string{"all_group", "selected_members"}},
						"subtotal_minor":       map[string]any{"type": "integer", "format": "int64"},
						"tax_minor":            map[string]any{"type": "integer", "format": "int64"},
						"tip_minor":            map[string]any{"type": "integer", "format": "int64"},
						"fee_minor":            map[string]any{"type": "integer", "format": "int64"},
						"discount_minor":       map[string]any{"type": "integer", "format": "int64"},
						"item_count":           map[string]any{"type": "integer"},
						"unclaimed_minor":      map[string]any{"type": "integer", "format": "int64"},
						"unclaimed_item_count": map[string]any{"type": "integer", "description": "Number of line items with at least one unclaimed unit, including zero-priced units. Omitted when zero."},
						"has_share_token":      map[string]any{"type": "boolean"},
						"receipt_id":           map[string]any{"type": []string{"string", "null"}},
						"expense_date":         map[string]any{"type": "string", "format": "date"},
						"created_by":           map[string]any{"type": "string"},
						"created_at":           map[string]any{"type": "string", "format": "date-time"},
						"updated_at":           map[string]any{"type": "string", "format": "date-time"},
						"splits":               map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/ExpenseSplit"}},
					},
				},
				"CreateExpenseRequest": map[string]any{
					"type":     "object",
					"required": []string{"title"},
					"properties": map[string]any{
						"title":               map[string]any{"type": "string"},
						"paid_currency":       map[string]any{"type": "string", "description": "Defaults to group.default_currency"},
						"paid_amount_minor":   map[string]any{"type": "integer", "format": "int64", "minimum": 1, "description": "Required for equal/exact/percentage; computed from items for itemized"},
						"settle_currency":     map[string]any{"type": "string", "description": "Defaults to paid_currency"},
						"settle_amount_minor": map[string]any{"type": "integer", "format": "int64", "minimum": 1},
						"fx_rate_micros":      map[string]any{"type": []string{"integer", "null"}, "format": "int64"},
						"fx_source":           map[string]any{"type": []string{"string", "null"}, "enum": []any{"manual", "auto", nil}},
						"paid_by_member_id":   map[string]any{"type": "string", "description": "Defaults to caller's group member ID"},
						"split_type":          map[string]any{"type": "string", "enum": []string{"equal", "exact", "percentage", "itemized"}},
						"split_scope":         map[string]any{"type": "string", "enum": []string{"all_group", "selected_members"}},
						"expense_date":        map[string]any{"type": "string", "format": "date", "description": "YYYY-MM-DD; defaults to today (UTC)"},
						"splits": map[string]any{
							"type": "array",
							"items": map[string]any{
								"type":     "object",
								"required": []string{"member_id"},
								"properties": map[string]any{
									"member_id":         map[string]any{"type": "string"},
									"share_minor":       map[string]any{"type": "integer", "format": "int64"},
									"input_value_minor": map[string]any{"type": "integer", "format": "int64", "description": "Exact minor units or percentage basis points (10000 = 100.00%)"},
								},
							},
						},
						"items":          map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/ExpenseItemInput"}},
						"tax_minor":      map[string]any{"type": "integer", "format": "int64", "minimum": 0},
						"tip_minor":      map[string]any{"type": "integer", "format": "int64", "minimum": 0},
						"fee_minor":      map[string]any{"type": "integer", "format": "int64", "minimum": 0},
						"discount_minor": map[string]any{"type": "integer", "format": "int64", "minimum": 0},
						"receipt_id":     map[string]any{"type": []string{"string", "null"}},
					},
				},
				"UpdateExpenseRequest": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"title":               map[string]any{"type": "string"},
						"paid_currency":       map[string]any{"type": "string"},
						"paid_amount_minor":   map[string]any{"type": "integer", "format": "int64"},
						"settle_currency":     map[string]any{"type": "string"},
						"settle_amount_minor": map[string]any{"type": "integer", "format": "int64"},
						"fx_rate_micros":      map[string]any{"type": []string{"integer", "null"}, "description": "A new rate reconverts the settle amount from the paid amount, unless settle_amount_minor is sent. Without one, a new paid amount uses the stored rate, and a new currency pair clears it"},
						"fx_source":           map[string]any{"type": []string{"string", "null"}},
						"paid_by_member_id":   map[string]any{"type": "string"},
						"split_type":          map[string]any{"type": "string", "enum": []string{"equal", "exact", "percentage"}},
						"split_scope":         map[string]any{"type": "string", "enum": []string{"all_group", "selected_members"}},
						"expense_date":        map[string]any{"type": "string", "format": "date"},
						"splits":              map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
					},
				},
				"BulkUpdateExpensesRequest": map[string]any{
					"type":     "object",
					"required": []string{"expense_ids"},
					"properties": map[string]any{
						"expense_ids":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "minItems": 1},
						"paid_currency":     map[string]any{"type": "string"},
						"settle_currency":   map[string]any{"type": "string"},
						"paid_by_member_id": map[string]any{"type": "string"},
						"split_type":        map[string]any{"type": "string", "enum": []string{"equal"}},
						"split_scope":       map[string]any{"type": "string", "enum": []string{"all_group", "selected_members"}},
					},
				},
				"BulkDeleteExpensesRequest": map[string]any{
					"type":     "object",
					"required": []string{"expense_ids"},
					"properties": map[string]any{
						"expense_ids": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "minItems": 1},
					},
				},
				"ExpenseAuditEvent": map[string]any{
					"type": "object",
					"required": []string{
						"seq",
						"id",
						"group_id",
						"expense_id",
						"actor_user_id",
						"actor_member_id",
						"actor_name",
						"auth_method",
						"action",
						"changes",
						"created_at",
					},
					"properties": map[string]any{
						"seq":             map[string]any{"type": "integer", "format": "int64", "description": "Monotonic sequence number used for deterministic ordering and cursor pagination"},
						"id":              map[string]any{"type": "string"},
						"group_id":        map[string]any{"type": "string"},
						"expense_id":      map[string]any{"type": "string"},
						"actor_user_id":   map[string]any{"type": []string{"string", "null"}},
						"actor_member_id": map[string]any{"type": []string{"string", "null"}},
						"actor_name":      map[string]any{"type": "string"},
						"auth_method":     map[string]any{"type": "string", "enum": []string{"session", "bearer"}},
						"action": map[string]any{
							"type": "string",
							"enum": []string{
								"created",
								"updated",
								"bulk_updated",
								"deleted",
								"restored",
								"backfilled",
								"split_settled",
								"settlement_voided",
							},
						},
						"changes": map[string]any{
							"type":                 "object",
							"additionalProperties": true,
							"description": "Action-specific structured payload: " +
								"`created` (full initial snapshot including optional fx_source, fx_rate_micros, and per-split input_value); " +
								"`updated`/`bulk_updated` (only changed fields: title, expense_date, paid_amount, settle_amount, fx_source, fx_rate_micros, paid_by, split_type, split_scope, splits with share/input diffs, receipt added/replaced/removed, settle_currency, split_type_current, is_fx); " +
								"`deleted` (`bulk`, `title`, `settle_amount_minor`, `settle_currency`); " +
								"`restored` (`title`, `settle_amount_minor`, `settle_currency`); " +
								"`backfilled` (`added_member_id`, `added_member_name`, `source`, `settle_currency`, `splits`); " +
								"`split_settled` / `settlement_voided` (settlement ID, parties, amount, and before/after totals paid toward the expense, left out when a voided payment no longer counted toward the split; `note`, `payment_method`, and `settlement_total_minor` are redacted for Bearer tokens lacking `read:balances`).",
						},
						"created_at": map[string]any{"type": "string", "format": "date-time"},
					},
				},
				"ExpenseHistoryResponse": map[string]any{
					"type": "object",
					"required": []string{
						"expense_id",
						"group_id",
						"events",
						"total",
						"limit",
						"offset",
						"has_more",
						"next_before_seq",
					},
					"properties": map[string]any{
						"expense_id":      map[string]any{"type": "string"},
						"group_id":        map[string]any{"type": "string"},
						"events":          map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/ExpenseAuditEvent"}},
						"total":           map[string]any{"type": "integer"},
						"limit":           map[string]any{"type": "integer"},
						"offset":          map[string]any{"type": "integer"},
						"has_more":        map[string]any{"type": "boolean"},
						"next_before_seq": map[string]any{"type": []string{"integer", "null"}, "format": "int64"},
					},
				},
				"Settlement": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id":             map[string]any{"type": "string"},
						"group_id":       map[string]any{"type": "string"},
						"from_member_id": map[string]any{"type": "string"},
						"to_member_id":   map[string]any{"type": "string"},
						"currency":       map[string]any{"type": "string"},
						"amount_minor":   map[string]any{"type": "integer", "format": "int64"},
						"expense_id":     map[string]any{"type": "string", "description": "The expense this payment was for; omitted for a general settle-up"},
						"payment_method": map[string]any{"type": "string", "enum": []string{"etransfer", "venmo", "zelle", "cashapp", "cash"}},
						"note":           map[string]any{"type": []string{"string", "null"}},
						"created_by":     map[string]any{"type": "string"},
						"created_at":     map[string]any{"type": "string", "format": "date-time"},
						"voided_at":      map[string]any{"type": []string{"string", "null"}, "format": "date-time"},
					},
				},
				"CreateSettlementRequest": map[string]any{
					"type":     "object",
					"required": []string{"from_member_id"},
					"properties": map[string]any{
						"expense_id":     map[string]any{"type": "string", "description": "Set to pay toward one expense. The recipient and currency then come from that expense."},
						"from_member_id": map[string]any{"type": "string"},
						"to_member_id":   map[string]any{"type": "string", "description": "Required unless expense_id is set"},
						"currency":       map[string]any{"type": "string", "description": "Required unless expense_id is set"},
						"amount_minor":   map[string]any{"type": "integer", "format": "int64", "minimum": 1, "description": "With expense_id: at most the share not yet paid toward it, which is also the default. Without: required, at most what the sender owes the group and the recipient is owed."},
						"payment_method": map[string]any{"type": "string", "enum": []string{"etransfer", "venmo", "zelle", "cashapp", "cash"}, "default": "cash"},
						"note":           map[string]any{"type": "string"},
					},
				},
				"GroupSnapshotResponse": map[string]any{
					"type":     "object",
					"required": []string{"group", "members", "expenses", "balances", "settlements"},
					"properties": map[string]any{
						"group":       map[string]any{"$ref": "#/components/schemas/Group"},
						"members":     map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/GroupMember"}},
						"expenses":    map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/Expense"}},
						"balances":    map[string]any{"$ref": "#/components/schemas/GroupBalancesResponse"},
						"settlements": map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/Settlement"}},
					},
				},
				"GroupBalancesResponse": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"group_id": map[string]any{"type": "string"},
						"currencies": map[string]any{
							"type": "array",
							"items": map[string]any{
								"type": "object",
								"properties": map[string]any{
									"currency":              map[string]any{"type": "string"},
									"total_spend_minor":     map[string]any{"type": "integer", "format": "int64"},
									"total_spend_formatted": map[string]any{"type": "string"},
									"member_balances":       map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
									"transfers":             map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
								},
							},
						},
						"unified_summary": map[string]any{"$ref": "#/components/schemas/UnifiedSummary"},
					},
				},
				"UnifiedSummary": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"default_currency": map[string]any{"type": "string", "description": "Group default currency into which active balances are converted"},
						"members": map[string]any{
							"type":  "array",
							"items": map[string]any{"$ref": "#/components/schemas/UnifiedMemberSummary"},
						},
						"fx_status": map[string]any{"$ref": "#/components/schemas/FXStatus"},
					},
				},
				"UnifiedMemberSummary": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"member_id":           map[string]any{"type": "string"},
						"display_name":        map[string]any{"type": "string"},
						"user_id":             map[string]any{"type": "string"},
						"is_claimed":          map[string]any{"type": "boolean"},
						"payment_method":      map[string]any{"type": "string"},
						"payment_handle":      map[string]any{"type": "string"},
						"net_minor":           map[string]any{"type": "integer", "format": "int64", "description": "Converted net balance in default_currency minor units (positive = owed, negative = owes, zero-sum across group)"},
						"formatted":           map[string]any{"type": "string"},
						"has_nonzero_balance": map[string]any{"type": "boolean", "description": "True if the member has a non-zero net balance in any currency, even if tiny foreign debt rounds to 0 in default_currency"},
						"currency_nets": map[string]any{
							"type": "array",
							"items": map[string]any{
								"type": "object",
								"properties": map[string]any{
									"currency":            map[string]any{"type": "string"},
									"net_minor":           map[string]any{"type": "integer", "format": "int64"},
									"formatted":           map[string]any{"type": "string"},
									"converted_minor":     map[string]any{"type": "integer", "format": "int64"},
									"converted_formatted": map[string]any{"type": "string"},
									"rate_used":           map[string]any{"type": "string"},
									"rate_date":           map[string]any{"type": "string"},
									"is_estimated":        map[string]any{"type": "boolean"},
								},
							},
						},
						"owes": map[string]any{
							"type": "array",
							"items": map[string]any{
								"type": "object",
								"properties": map[string]any{
									"to_member_id":        map[string]any{"type": "string"},
									"to_display_name":     map[string]any{"type": "string"},
									"to_payment_method":   map[string]any{"type": "string"},
									"to_payment_handle":   map[string]any{"type": "string"},
									"currency":            map[string]any{"type": "string"},
									"amount_minor":        map[string]any{"type": "integer", "format": "int64"},
									"formatted":           map[string]any{"type": "string"},
									"converted_minor":     map[string]any{"type": "integer", "format": "int64"},
									"converted_formatted": map[string]any{"type": "string"},
								},
							},
						},
						"owed_by": map[string]any{
							"type": "array",
							"items": map[string]any{
								"type": "object",
								"properties": map[string]any{
									"from_member_id":      map[string]any{"type": "string"},
									"from_display_name":   map[string]any{"type": "string"},
									"currency":            map[string]any{"type": "string"},
									"amount_minor":        map[string]any{"type": "integer", "format": "int64"},
									"formatted":           map[string]any{"type": "string"},
									"converted_minor":     map[string]any{"type": "integer", "format": "int64"},
									"converted_formatted": map[string]any{"type": "string"},
								},
							},
						},
					},
				},
				"FXStatus": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"all_converted":      map[string]any{"type": "boolean"},
						"has_stale_rates":    map[string]any{"type": "boolean"},
						"missing_currencies": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"rates_applied": map[string]any{
							"type": "array",
							"items": map[string]any{
								"type": "object",
								"properties": map[string]any{
									"base_currency":  map[string]any{"type": "string"},
									"quote_currency": map[string]any{"type": "string"},
									"rate_date":      map[string]any{"type": "string"},
									"effective_date": map[string]any{"type": "string"},
									"rate":           map[string]any{"type": "string"},
									"source":         map[string]any{"type": "string"},
									"is_stale":       map[string]any{"type": "boolean"},
								},
							},
						},
					},
				},
				"BalanceSearchResponse": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"items": map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
					},
				},
				"GroupDigestResponse": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"group_id":           map[string]any{"type": "string"},
						"group_name":         map[string]any{"type": "string"},
						"generated_at":       map[string]any{"type": "string", "format": "date-time"},
						"member_count":       map[string]any{"type": "integer"},
						"balances":           map[string]any{"$ref": "#/components/schemas/GroupBalancesResponse"},
						"recent_expenses":    map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/Expense"}},
						"recent_settlements": map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/Settlement"}},
						"unclaimed_members":  map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/GroupMember"}},
						"summary":            map[string]any{"type": "object"},
					},
				},
				"ExpenseItemInput": map[string]any{
					"type":     "object",
					"required": []string{"description", "amount_minor"},
					"properties": map[string]any{
						"description":      map[string]any{"type": "string"},
						"quantity":         map[string]any{"type": "integer", "minimum": 1, "default": 1},
						"unit_price_minor": map[string]any{"type": []string{"integer", "null"}, "format": "int64"},
						"amount_minor":     map[string]any{"type": "integer", "format": "int64", "minimum": 0},
						"member_ids":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional shorthand claiming all units 1..quantity"},
						"unit_claimants":   map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}, "description": "Optional per-unit map of 1-indexed unit_index -> member_ids"},
					},
				},
				"ExpenseItemClaim": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"item_id":    map[string]any{"type": "string"},
						"unit_index": map[string]any{"type": "integer", "minimum": 1},
						"member_id":  map[string]any{"type": "string"},
					},
				},
				"ExpenseItem": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id":               map[string]any{"type": "string"},
						"expense_id":       map[string]any{"type": "string"},
						"position":         map[string]any{"type": "integer"},
						"description":      map[string]any{"type": "string"},
						"quantity":         map[string]any{"type": "integer", "minimum": 1},
						"unit_price_minor": map[string]any{"type": []string{"integer", "null"}, "format": "int64"},
						"amount_minor":     map[string]any{"type": "integer", "format": "int64"},
						"created_at":       map[string]any{"type": "string", "format": "date-time"},
						"updated_at":       map[string]any{"type": "string", "format": "date-time"},
						"claims":           map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/ExpenseItemClaim"}},
					},
				},
				"ItemizedMemberBreakdown": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"member_id":           map[string]any{"type": "string"},
						"item_subtotal_minor": map[string]any{"type": "integer", "format": "int64"},
						"extras_minor":        map[string]any{"type": "integer", "format": "int64"},
						"total_minor":         map[string]any{"type": "integer", "format": "int64"},
						"settle_minor":        map[string]any{"type": "integer", "format": "int64"},
					},
				},
				"ItemizedSummary": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"items_subtotal_minor":        map[string]any{"type": "integer", "format": "int64"},
						"unclaimed_minor":             map[string]any{"type": "integer", "format": "int64"},
						"unclaimed_with_extras_minor": map[string]any{"type": "integer", "format": "int64"},
						"tax_minor":                   map[string]any{"type": "integer", "format": "int64"},
						"tip_minor":                   map[string]any{"type": "integer", "format": "int64"},
						"fee_minor":                   map[string]any{"type": "integer", "format": "int64"},
						"discount_minor":              map[string]any{"type": "integer", "format": "int64"},
						"extras_net_minor":            map[string]any{"type": "integer", "format": "int64"},
						"total_minor":                 map[string]any{"type": "integer", "format": "int64"},
						"settle_total_minor":          map[string]any{"type": "integer", "format": "int64"},
						"members":                     map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/ItemizedMemberBreakdown"}},
						"splits":                      map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/ExpenseSplit"}},
					},
				},
				"ItemizedDetailResponse": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"expense":           map[string]any{"$ref": "#/components/schemas/Expense"},
						"items":             map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/ExpenseItem"}},
						"members":           map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/GroupMember"}},
						"summary":           map[string]any{"$ref": "#/components/schemas/ItemizedSummary"},
						"has_receipt":       map[string]any{"type": "boolean"},
						"receipt_id":        map[string]any{"type": []string{"string", "null"}},
						"viewer_member_id":  map[string]any{"type": []string{"string", "null"}},
						"can_assign_others": map[string]any{"type": "boolean"},
					},
				},
				"ItemizedItemMutationResponse": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"item":              map[string]any{"$ref": "#/components/schemas/ExpenseItem"},
						"expense":           map[string]any{"$ref": "#/components/schemas/Expense"},
						"items":             map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/ExpenseItem"}},
						"members":           map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/GroupMember"}},
						"summary":           map[string]any{"$ref": "#/components/schemas/ItemizedSummary"},
						"has_receipt":       map[string]any{"type": "boolean"},
						"receipt_id":        map[string]any{"type": []string{"string", "null"}},
						"viewer_member_id":  map[string]any{"type": []string{"string", "null"}},
						"can_assign_others": map[string]any{"type": "boolean"},
					},
				},
				"CreateItemizedExpenseRequest": map[string]any{
					"type":     "object",
					"required": []string{"title", "items"},
					"properties": map[string]any{
						"title":               map[string]any{"type": "string"},
						"paid_currency":       map[string]any{"type": "string"},
						"settle_currency":     map[string]any{"type": "string"},
						"fx_rate_micros":      map[string]any{"type": []string{"integer", "null"}, "format": "int64"},
						"fx_source":           map[string]any{"type": []string{"string", "null"}, "enum": []any{"manual", "auto", nil}},
						"paid_amount_minor":   map[string]any{"type": []string{"integer", "null"}, "format": "int64"},
						"settle_amount_minor": map[string]any{"type": []string{"integer", "null"}, "format": "int64"},
						"paid_by_member_id":   map[string]any{"type": "string"},
						"expense_date":        map[string]any{"type": "string", "format": "date"},
						"tax_minor":           map[string]any{"type": "integer", "format": "int64", "minimum": 0},
						"tip_minor":           map[string]any{"type": "integer", "format": "int64", "minimum": 0},
						"fee_minor":           map[string]any{"type": "integer", "format": "int64", "minimum": 0},
						"discount_minor":      map[string]any{"type": "integer", "format": "int64", "minimum": 0},
						"receipt_id":          map[string]any{"type": []string{"string", "null"}},
						"items":               map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/ExpenseItemInput"}},
					},
				},
				"UpdateItemizedExpenseRequest": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"title":             map[string]any{"type": "string"},
						"expense_date":      map[string]any{"type": "string", "format": "date"},
						"paid_by_member_id": map[string]any{"type": "string"},
						"tax_minor":         map[string]any{"type": "integer", "format": "int64"},
						"tip_minor":         map[string]any{"type": "integer", "format": "int64"},
						"fee_minor":         map[string]any{"type": "integer", "format": "int64"},
						"discount_minor":    map[string]any{"type": "integer", "format": "int64"},
						"items":             map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/ExpenseItemInput"}},
						"receipt_id":        map[string]any{"type": "string"},
					},
				},
				"AddExpenseItemRequest": map[string]any{
					"allOf": []map[string]any{
						{"$ref": "#/components/schemas/ExpenseItemInput"},
						{"type": "object", "properties": map[string]any{
							"position": map[string]any{"type": "integer", "description": "Item order. Omit to append after existing items."},
						}},
					},
				},
				"UpdateItemRequest": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"description":      map[string]any{"type": "string"},
						"quantity":         map[string]any{"type": "integer", "minimum": 1},
						"unit_price_minor": map[string]any{"type": []string{"integer", "null"}, "format": "int64"},
						"clear_unit_price": map[string]any{"type": "boolean"},
						"amount_minor":     map[string]any{"type": "integer", "format": "int64"},
						"position":         map[string]any{"type": "integer"},
					},
				},
				"SetItemClaimsRequest": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"unit_index": map[string]any{"type": []string{"integer", "null"}, "minimum": 1, "description": "Omit or null to target all units 1..quantity; set 1..quantity for a single unit"},
						"member_id":  map[string]any{"type": "string", "description": "Single-member toggle target (guests may only target themselves)"},
						"on":         map[string]any{"type": []string{"boolean", "null"}, "description": "Explicit on/off state for single-member mode"},
						"member_ids": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Batch claimant replacement (full group members only; empty array clears claims)"},
						"all":        map[string]any{"type": "boolean", "description": "Assign all active eligible members on the expense atomically server-side (full group members only)"},
					},
				},
				"SetExpenseClaimsRequest": map[string]any{
					"type":     "object",
					"required": []string{"items"},
					"properties": map[string]any{
						"items": map[string]any{
							"type": "array", "minItems": 1, "description": "Operations applied in order in one transaction.",
							"items": map[string]any{
								"type":     "object",
								"required": []string{"item_id"},
								"oneOf": []map[string]any{
									{"required": []string{"member_ids"}},
									{"required": []string{"all"}, "properties": map[string]any{"all": map[string]any{"const": true}}},
									{"required": []string{"member_id", "on"}},
								},
								"dependentRequired": map[string][]string{
									"member_id": {"on"},
									"on":        {"member_id"},
								},
								"properties": map[string]any{
									"item_id":    map[string]any{"type": "string"},
									"unit_index": map[string]any{"type": []string{"integer", "null"}, "minimum": 1, "description": "Omit or set to null to apply to every unit."},
									"member_id":  map[string]any{"type": "string", "description": "Set or remove the specified member's claims. Guests may only name their own member ID."},
									"on":         map[string]any{"type": "boolean", "description": "Explicit on or off state when member_id is provided."},
									"member_ids": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Replace claimants on the target units. For guests, use their own member ID to claim or an empty array to remove their own claims while preserving everyone else's."},
									"all":        map[string]any{"type": "boolean", "description": "Assign all active eligible members. Available to full group members."},
								},
							},
						},
					},
				},
				"ReceiptDiscrepancy": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"code":     map[string]any{"type": "string"},
						"severity": map[string]any{"type": "string", "enum": []string{"error", "warning"}},
						"field":    map[string]any{"type": "string"},
						"message":  map[string]any{"type": "string"},
						"details":  map[string]any{"type": "object", "additionalProperties": true},
					},
				},
				"ValidatedReceiptExtraction": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"provider":                 map[string]any{"type": "string"},
						"merchant":                 map[string]any{"type": "string"},
						"description":              map[string]any{"type": "string"},
						"expense_date":             map[string]any{"type": "string"},
						"currency":                 map[string]any{"type": "string"},
						"detected_currency":        map[string]any{"type": "string", "description": "Explicitly detected ISO 4217 currency printed on the receipt; omitted when currency was ambiguous (e.g. bare $) or unsupported and fell back"},
						"items":                    map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
						"extracted_subtotal_minor": map[string]any{"type": []string{"integer", "null"}, "format": "int64"},
						"computed_subtotal_minor":  map[string]any{"type": "integer", "format": "int64"},
						"tax_minor":                map[string]any{"type": "integer", "format": "int64"},
						"tip_minor":                map[string]any{"type": "integer", "format": "int64"},
						"fee_minor":                map[string]any{"type": "integer", "format": "int64"},
						"discount_minor":           map[string]any{"type": "integer", "format": "int64"},
						"extracted_total_minor":    map[string]any{"type": []string{"integer", "null"}, "format": "int64"},
						"computed_total_minor":     map[string]any{"type": "integer", "format": "int64"},
						"confidence":               map[string]any{"type": "string", "enum": []string{"high", "medium", "low"}},
						"notes":                    map[string]any{"type": "string"},
						"discrepancies":            map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/ReceiptDiscrepancy"}},
					},
				},
				"UploadReceiptResponse": map[string]any{
					"type":     "object",
					"required": []string{"receipt_id", "image_url"},
					"properties": map[string]any{
						"receipt_id": map[string]any{"type": "string"},
						"image_url":  map[string]any{"type": "string"},
					},
				},
				"ExtractReceiptRequest": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"group_id": map[string]any{"type": "string", "description": "Optional group ID for fallback currency resolution"},
						"currency": map[string]any{"type": "string", "description": "Optional ISO 4217 fallback currency code"},
					},
				},
				"SetExpenseReceiptRequest": map[string]any{
					"type":     "object",
					"required": []string{"receipt_id"},
					"properties": map[string]any{
						"receipt_id":          map[string]any{"type": "string"},
						"expected_receipt_id": map[string]any{"type": "string", "description": "Optional optimistic lock (\"\" expects no current receipt); returns 409 RECEIPT_CONFLICT on mismatch"},
					},
				},
				"ScanReceiptResponse": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"receipt_id":    map[string]any{"type": "string"},
						"image_url":     map[string]any{"type": "string"},
						"provider":      map[string]any{"type": "string"},
						"extraction":    map[string]any{"$ref": "#/components/schemas/ValidatedReceiptExtraction"},
						"discrepancies": map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/ReceiptDiscrepancy"}},
					},
				},
				"CreateReceiptFirstExpenseRequest": map[string]any{
					"type":     "object",
					"required": []string{"title", "items"},
					"properties": map[string]any{
						"group_id":           map[string]any{"type": "string", "description": "Optional; when empty, a new group is auto-created"},
						"group_name":         map[string]any{"type": "string"},
						"initial_members":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"title":              map[string]any{"type": "string"},
						"expense_date":       map[string]any{"type": "string", "format": "date"},
						"currency":           map[string]any{"type": "string"},
						"paid_currency":      map[string]any{"type": "string"},
						"settle_currency":    map[string]any{"type": "string"},
						"paid_by_member_id":  map[string]any{"type": "string"},
						"receipt_id":         map[string]any{"type": []string{"string", "null"}},
						"tax_minor":          map[string]any{"type": "integer", "format": "int64"},
						"tip_minor":          map[string]any{"type": "integer", "format": "int64"},
						"fee_minor":          map[string]any{"type": "integer", "format": "int64"},
						"discount_minor":     map[string]any{"type": "integer", "format": "int64"},
						"items":              map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/ExpenseItemInput"}},
						"create_share_token": map[string]any{"type": "boolean", "description": "Also create a share link. Bearer API tokens need manage:invites"},
					},
				},
				"CreateReceiptFirstExpenseResponse": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"group":         map[string]any{"$ref": "#/components/schemas/Group"},
						"created_group": map[string]any{"type": "boolean"},
						"members":       map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/GroupMember"}},
						"detail":        map[string]any{"$ref": "#/components/schemas/ItemizedDetailResponse"},
						"share_token":   map[string]any{"type": "string"},
						"share_path":    map[string]any{"type": "string"},
						"share_url":     map[string]any{"type": "string"},
					},
				},
				"ShareLinkRequest": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"reset": map[string]any{"type": "boolean", "default": false, "description": "Set true to rotate the durable share token, invalidating the prior link"},
					},
				},
				"ShareLinkResponse": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"share_token": map[string]any{"type": "string"},
						"share_path":  map[string]any{"type": "string"},
						"share_url":   map[string]any{"type": "string"},
					},
				},
				"JoinSharedExpenseRequest": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"member_id":    map[string]any{"type": "string", "description": "Optional unclaimed seat ID to claim; any ID in claimable_member_ids"},
						"display_name": map[string]any{"type": "string", "description": "Optional display name for a new seat (defaults to the account name). When a legacy expense_only guest upgrades, renames their seat; omit to keep its name"},
					},
				},
				"SharedMember": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id":             map[string]any{"type": "string"},
						"display_name":   map[string]any{"type": "string"},
						"is_claimed":     map[string]any{"type": "boolean"},
						"user_id":        map[string]any{"type": []string{"string", "null"}, "description": "Omitted when caller lacks expense access"},
						"role":           map[string]any{"type": "string", "enum": []string{"owner", "member"}},
						"access_scope":   map[string]any{"type": "string", "enum": []string{"group", "expense_only"}},
						"payment_method": map[string]any{"type": "string", "description": "Only populated on the expense payer for authorized viewers"},
						"payment_handle": map[string]any{"type": "string", "description": "Only populated on the expense payer for authorized viewers"},
						"joined_at":      map[string]any{"type": "string", "format": "date-time"},
						"claimed_at":     map[string]any{"type": []string{"string", "null"}, "format": "date-time"},
					},
				},
				"SharedExpenseResponse": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"group_id":             map[string]any{"type": "string"},
						"group_name":           map[string]any{"type": "string"},
						"authenticated":        map[string]any{"type": "boolean"},
						"is_group_member":      map[string]any{"type": "boolean"},
						"viewer_member_id":     map[string]any{"type": []string{"string", "null"}},
						"can_assign_others":    map[string]any{"type": "boolean"},
						"can_access_receipt":   map[string]any{"type": "boolean"},
						"claimable_member_ids": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Every unclaimed seat in the group"},
						"viewer_payable_minor": map[string]any{"type": []string{"integer", "null"}, "format": "int64", "description": "Suggested payment to the payer: the viewer's unpaid share, capped by what the viewer owes and what the payer is owed. Omitted for non-members"},
						"viewer_net_minor":     map[string]any{"type": []string{"integer", "null"}, "format": "int64", "description": "The viewer's net in the expense's settle currency, positive when the group owes them. Omitted for non-members"},
						"expense":              map[string]any{"$ref": "#/components/schemas/Expense"},
						"items":                map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/ExpenseItem"}},
						"members":              map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/SharedMember"}},
						"summary":              map[string]any{"$ref": "#/components/schemas/ItemizedSummary"},
						"has_receipt":          map[string]any{"type": "boolean"},
						"receipt_id":           map[string]any{"type": []string{"string", "null"}},
					},
				},
			},
		},
	}
}
