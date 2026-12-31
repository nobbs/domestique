package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	openapi "github.com/nobbs/domestique/internal/httpapi/contract"
	"github.com/nobbs/domestique/internal/session"
)

// bearerToken is the credential of an Authorization header, reporting false when
// the request presents none.
func bearerToken(request *http.Request) (string, bool) {
	scheme, credential, _ := strings.Cut(request.Header.Get("Authorization"), " ")
	if !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}

	return strings.TrimSpace(credential), true
}

// tokenGated admits an API token as well as a browser session. A request that
// presents a token is judged by it alone, never by a cookie sent beside it, and
// everything it does is logged under the token's id.
func (h *Handler) tokenGated(next http.Handler) http.Handler {
	bySession := h.gated(next)

	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		wire, presented := bearerToken(request)
		if !presented || h.tokens == nil {
			bySession.ServeHTTP(writer, request)

			return
		}
		identity, err := h.tokens.Verify(request.Context(), wire)
		if errors.Is(err, session.ErrTokenInvalid) {
			writer.Header().Set("WWW-Authenticate", "Bearer")
			h.error(writer, http.StatusUnauthorized, "unauthorized", "an authenticated identity is required")

			return
		}
		if err != nil {
			h.unavailable(writer)

			return
		}

		recorder := &statusRecorder{ResponseWriter: writer, status: http.StatusOK}
		defer func() {
			slog.Info("api token request",
				"token_id", identity.Token.ID,
				"method", request.Method,
				"path", pathClass(request.URL.Path),
				"status", recorder.status,
			)
		}()
		// Decided on the method, ahead of the contract, so that a read-only token
		// stays one whatever an operation declares.
		if !identity.Token.Writable && request.Method != http.MethodGet && request.Method != http.MethodHead {
			h.error(recorder, http.StatusForbidden, "token_read_only", "this API token may only read")

			return
		}
		next.ServeHTTP(recorder, request.WithContext(
			context.WithValue(request.Context(), identityKey{}, identity)))
	})
}

// browserOnly refuses an API token whatever the contract says: a token that
// could mint another would survive its own revocation.
func (h *Handler) browserOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		if identityOf(request.Context()).Token != nil {
			h.tokenNotAdmitted(writer)

			return
		}
		next(writer, request)
	}
}

// tokenNotAdmitted is what an API token is told by an operation that needs a
// browser session.
func (h *Handler) tokenNotAdmitted(writer http.ResponseWriter) {
	h.error(writer, http.StatusForbidden, "token_not_admitted", "this operation needs a browser session")
}

// ListAPITokens answers every live token, without any token's value.
func (h *Handler) ListAPITokens(writer http.ResponseWriter, request *http.Request) {
	tokens, err := h.tokens.List(request.Context())
	if err != nil {
		h.unavailable(writer)

		return
	}
	list := openapi.APITokenList{Tokens: make([]openapi.APIToken, len(tokens))}
	for index := range tokens {
		list.Tokens[index] = apiTokenOf(&tokens[index])
	}
	h.writeJSON(writer, http.StatusOK, list)
}

// CreateAPIToken mints a token acting as the calling admin, and answers with its
// value for the only time.
func (h *Handler) CreateAPIToken(writer http.ResponseWriter, request *http.Request) {
	body, ok := settingsBody[openapi.APITokenCreate](h, writer, request)
	if !ok {
		return
	}
	// The contract bounds the length but admits a name of spaces alone.
	if strings.TrimSpace(body.Name) == "" {
		h.error(writer, http.StatusBadRequest, "invalid_request", "a token needs a name")

		return
	}
	lifetime := session.NoExpiry
	if body.ExpiresInDays != nil {
		lifetime = time.Duration(*body.ExpiresInDays) * 24 * time.Hour
	}
	value, token, err := h.tokens.Create(
		request.Context(), identityOf(request.Context()), body.Name, body.Writable, lifetime,
	)
	if err != nil {
		h.unavailable(writer)

		return
	}
	slog.Info("api token created",
		"token_id", token.ID, "writable", token.Writable, "expires", !token.ExpiresAt.IsZero())
	h.writeJSON(writer, http.StatusCreated, openapi.APITokenCreated{Value: value, Token: apiTokenOf(&token)})
}

// RevokeAPIToken ends a token; the next request presenting it is refused.
func (h *Handler) RevokeAPIToken(writer http.ResponseWriter, request *http.Request) {
	id, err := strconv.ParseInt(request.PathValue("tokenId"), 10, 64)
	if err != nil {
		h.notFound(writer)

		return
	}
	revoked, err := h.tokens.Revoke(request.Context(), id)
	if err != nil {
		h.unavailable(writer)

		return
	}
	if !revoked {
		h.notFound(writer)

		return
	}
	slog.Info("api token revoked", "token_id", id)
	writer.WriteHeader(http.StatusNoContent)
}

func apiTokenOf(token *session.Token) openapi.APIToken {
	view := openapi.APIToken{
		ID: token.ID, Name: token.Name, Owner: token.Owner, Writable: token.Writable,
		CreatedAt: token.CreatedAt.UTC(),
	}
	if !token.ExpiresAt.IsZero() {
		expiresAt := token.ExpiresAt.UTC()
		view.ExpiresAt = &expiresAt
	}
	if !token.LastUsedAt.IsZero() {
		lastUsedAt := token.LastUsedAt.UTC()
		view.LastUsedAt = &lastUsedAt
	}

	return view
}
