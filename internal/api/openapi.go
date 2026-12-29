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

// ServeOpenAPISpec serves the SplitWithFriends OpenAPI 3.1.0 JSON specification.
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
			"title":   "SplitWithFriends API",
			"version": "1.0.0",
			"description": "Self-hosted group expense splitting API designed for both web clients and programmatic agents. " +
				"All monetary values are represented as exact integer minor units (`*_minor`, e.g. cents for USD/CAD/EUR, whole units for 0-decimal currencies like VND/JPY/KRW/IDR/TWD). " +
				"Bearer tokens (`Authorization: Bearer swf_...`) enforce least-privilege scopes; browser sessions use the `swf_session` HttpOnly cookie with `X-CSRF-Token` on mutating requests. " +
				"POST creation endpoints support safe retries via the `Idempotency-Key` header (replays include `X-Idempotent-Replay: true`).",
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
						"201": map[string]any{"description": "Account created", "content": jsonContent("AuthSessionResponse")},
						"400": errorResponse("Validation error"),
						"409": errorResponse("Email already taken"),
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
						"201": map[string]any{"description": "Account created", "content": jsonContent("AuthSessionResponse")},
						"400": errorResponse("Validation error"),
						"409": errorResponse("Email already taken"),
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
						"200": map[string]any{"description": "List of groups"},
					},
				},
				"post": map[string]any{
					"tags":        []string{"Groups"},
					"summary":     "Create a new expense group",
					"operationId": "createGroup",
					"security":    scopedSecurity(auth.ScopeManageGroups),
					"parameters":  []map[string]any{idempotencyParamRef},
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
					"responses": map[string]any{
						"200": map[string]any{"description": "Group updated", "content": jsonContent("Group")},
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
						"200": map[string]any{"description": "Invite preview"},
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
						"200": map[string]any{"description": "Joined group"},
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
						{"name": "status", "in": "query", "schema": map[string]any{"type": "string", "enum": []string{"all", "settled", "unsettled"}}, "description": "Filter by settlement status (alias: settled)"},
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
					"summary":     "Create an expense with equal, exact, or percentage splits",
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
						"403": errorResponse("Not a group member or insufficient scope"),
						"409": errorResponse("Idempotency conflict"),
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
						"400": errorResponse("Validation error"),
						"404": errorResponse("One or more expenses not found in group"),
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
						"400": errorResponse("Validation error"),
						"404": errorResponse("Expense not found"),
						"409": errorResponse("Incompatible with settled splits"),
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
			"/api/v1/groups/{id}/settlements": map[string]any{
				"get": map[string]any{
					"tags":        []string{"Settlements"},
					"summary":     "List non-voided group settlements with split allocations",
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
					"summary":     "Record an expense_split, balance_total, or partial settlement",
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
						"409": errorResponse("Expense split already settled or idempotency conflict"),
					},
				},
			},
			"/api/v1/settlements/{id}/void": map[string]any{
				"post": map[string]any{
					"tags":        []string{"Settlements"},
					"summary":     "Void a settlement and atomically roll back expense_splits.settled_minor",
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
					"summary":     "Compute per-currency member net balances, suggested transfers, unsettled splits, and unified default-currency FX summary",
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
						{"name": "status", "in": "query", "schema": map[string]any{"type": "string", "enum": []string{"unsettled", "settled", "all"}, "default": "unsettled"}},
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "Matching balances and itemized splits", "content": jsonContent("BalanceSearchResponse")},
					},
				},
			},
			"/api/v1/groups/{id}/digest": map[string]any{
				"get": map[string]any{
					"tags":        []string{"Balances"},
					"summary":     "Compact agent summary of who owes whom, oldest unsettled expenses, unclaimed seats, and recent activity",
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
					"description": "Client-generated idempotency key (up to 256 chars) for safely retrying POST requests. Replayed responses include X-Idempotent-Replay: true.",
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
						"name":           map[string]any{"type": "string"},
						"email":          map[string]any{"type": "string", "format": "email"},
						"password":       map[string]any{"type": "string", "minLength": 6},
						"payment_method": map[string]any{"type": "string", "enum": []string{"", "etransfer", "venmo", "zelle", "cashapp", "cash"}},
						"payment_handle": map[string]any{"type": "string"},
					},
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
						"name":           map[string]any{"type": "string"},
						"payment_method": map[string]any{"type": "string", "enum": []string{"", "etransfer", "venmo", "zelle", "cashapp", "cash"}},
						"payment_handle": map[string]any{"type": "string"},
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
						"id":             map[string]any{"type": "string"},
						"name":           map[string]any{"type": "string"},
						"email":          map[string]any{"type": "string"},
						"payment_method": map[string]any{"type": "string"},
						"payment_handle": map[string]any{"type": "string"},
						"created_at":     map[string]any{"type": "string", "format": "date-time"},
					},
				},
				"Group": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id":                   map[string]any{"type": "string"},
						"name":                 map[string]any{"type": "string"},
						"default_currency":     map[string]any{"type": "string"},
						"available_currencies": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"default_split_type":   map[string]any{"type": "string", "enum": []string{"equal", "exact", "percentage"}},
						"simplify_debts":       map[string]any{"type": "boolean"},
						"invite_token":         map[string]any{"type": "string"},
						"created_by":           map[string]any{"type": "string"},
						"created_at":           map[string]any{"type": "string", "format": "date-time"},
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
						"backfill_historical":              map[string]any{"type": "boolean", "default": false, "description": "If true, retroactively add this member to eligible unsettled all_group equal expenses"},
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
						"settled_minor":     map[string]any{"type": "integer", "format": "int64"},
						"settled_at":        map[string]any{"type": []string{"string", "null"}, "format": "date-time"},
					},
				},
				"Expense": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id":                  map[string]any{"type": "string"},
						"group_id":            map[string]any{"type": "string"},
						"title":               map[string]any{"type": "string"},
						"paid_currency":       map[string]any{"type": "string"},
						"paid_amount_minor":   map[string]any{"type": "integer", "format": "int64"},
						"settle_currency":     map[string]any{"type": "string"},
						"settle_amount_minor": map[string]any{"type": "integer", "format": "int64"},
						"fx_rate_micros":      map[string]any{"type": []string{"integer", "null"}, "format": "int64"},
						"fx_source":           map[string]any{"type": []string{"string", "null"}, "enum": []any{"manual", "auto", nil}},
						"paid_by_member_id":   map[string]any{"type": "string"},
						"split_type":          map[string]any{"type": "string", "enum": []string{"equal", "exact", "percentage"}},
						"split_scope":         map[string]any{"type": "string", "enum": []string{"all_group", "selected_members"}},
						"expense_date":        map[string]any{"type": "string", "format": "date"},
						"created_by":          map[string]any{"type": "string"},
						"created_at":          map[string]any{"type": "string", "format": "date-time"},
						"updated_at":          map[string]any{"type": "string", "format": "date-time"},
						"splits":              map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/ExpenseSplit"}},
					},
				},
				"CreateExpenseRequest": map[string]any{
					"type":     "object",
					"required": []string{"title", "paid_amount_minor"},
					"properties": map[string]any{
						"title":               map[string]any{"type": "string"},
						"paid_currency":       map[string]any{"type": "string", "description": "Defaults to group.default_currency"},
						"paid_amount_minor":   map[string]any{"type": "integer", "format": "int64", "minimum": 1},
						"settle_currency":     map[string]any{"type": "string", "description": "Defaults to paid_currency"},
						"settle_amount_minor": map[string]any{"type": "integer", "format": "int64", "minimum": 1},
						"fx_rate_micros":      map[string]any{"type": []string{"integer", "null"}, "format": "int64"},
						"fx_source":           map[string]any{"type": []string{"string", "null"}, "enum": []any{"manual", "auto", nil}},
						"paid_by_member_id":   map[string]any{"type": "string", "description": "Defaults to caller's group member ID"},
						"split_type":          map[string]any{"type": "string", "enum": []string{"equal", "exact", "percentage"}},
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
						"fx_rate_micros":      map[string]any{"type": []string{"integer", "null"}},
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
				"SettlementSplitAllocation": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"settlement_id": map[string]any{"type": "string"},
						"expense_id":    map[string]any{"type": "string"},
						"member_id":     map[string]any{"type": "string"},
						"amount_minor":  map[string]any{"type": "integer", "format": "int64"},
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
						"mode":           map[string]any{"type": "string", "enum": []string{"expense_split", "balance_total", "partial"}},
						"payment_method": map[string]any{"type": "string", "enum": []string{"etransfer", "venmo", "zelle", "cashapp", "cash"}},
						"note":           map[string]any{"type": []string{"string", "null"}},
						"created_by":     map[string]any{"type": "string"},
						"created_at":     map[string]any{"type": "string", "format": "date-time"},
						"voided_at":      map[string]any{"type": []string{"string", "null"}, "format": "date-time"},
						"allocations":    map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/SettlementSplitAllocation"}},
						"splits":         map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/SettlementSplitAllocation"}},
					},
				},
				"CreateSettlementRequest": map[string]any{
					"type":     "object",
					"required": []string{"from_member_id"},
					"properties": map[string]any{
						"mode":           map[string]any{"type": "string", "enum": []string{"expense_split", "balance_total", "partial"}},
						"expense_id":     map[string]any{"type": "string", "description": "Required when mode is expense_split"},
						"from_member_id": map[string]any{"type": "string"},
						"to_member_id":   map[string]any{"type": "string", "description": "Required for balance_total and partial"},
						"currency":       map[string]any{"type": "string", "description": "Required for balance_total and partial"},
						"amount_minor":   map[string]any{"type": "integer", "format": "int64", "minimum": 1, "description": "Optional for expense_split (defaults to remaining share)"},
						"payment_method": map[string]any{"type": "string", "enum": []string{"etransfer", "venmo", "zelle", "cashapp", "cash"}, "default": "cash"},
						"note":           map[string]any{"type": "string"},
					},
				},
				"GroupBalancesResponse": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"group_id":       map[string]any{"type": "string"},
						"simplify_debts": map[string]any{"type": "boolean"},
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
									"simplified_transfers":  map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
									"pairwise_transfers":    map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
									"direct_transfers":      map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
									"unsettled_splits":      map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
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
									"mode":                map[string]any{"type": "string", "enum": []string{"simplified", "direct"}},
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
									"mode":                map[string]any{"type": "string", "enum": []string{"simplified", "direct"}},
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
						"items":            map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
						"unsettled_splits": map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
					},
				},
				"GroupDigestResponse": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"group_id":                  map[string]any{"type": "string"},
						"group_name":                map[string]any{"type": "string"},
						"generated_at":              map[string]any{"type": "string", "format": "date-time"},
						"member_count":              map[string]any{"type": "integer"},
						"balances":                  map[string]any{"$ref": "#/components/schemas/GroupBalancesResponse"},
						"oldest_unsettled_expenses": map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/Expense"}},
						"recent_expenses":           map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/Expense"}},
						"recent_settlements":        map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/Settlement"}},
						"unclaimed_members":         map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/GroupMember"}},
						"summary":                   map[string]any{"type": "object"},
					},
				},
			},
		},
	}
}
