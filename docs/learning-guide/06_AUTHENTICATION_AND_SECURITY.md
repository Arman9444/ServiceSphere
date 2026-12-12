# 06 — Authentication and Security

## What problem it solves

- **Authentication** answers "who are you?" (log in, stay logged in, log out).
- **Authorization** answers "what may you do?" (roles and ownership).
- **Security hardening** makes the common attacks fail: stolen passwords, stolen tokens, cross-site request forgery, brute force, information leaks.

A single mistake here can expose every user's data, so ServiceSphere uses well-known patterns and documents its threats in `docs/security/THREAT_MODEL.md`.

## How ServiceSphere does it

### 1. Storing passwords: Argon2id

Passwords are never stored. A **slow, salted hash** is stored instead (`internal/auth/password.go`, ADR-008):

```go
func (h *PasswordHasher) Hash(password string) (string, error) {
	salt := make([]byte, h.SaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, h.Iterations, h.Memory, h.Parallelism, h.KeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, h.Memory, h.Iterations, h.Parallelism,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}
```

- **Argon2id** is *memory-hard*. With the defaults (`ARGON2_MEMORY_KIB=65536`, i.e. 64 MiB, 1 iteration, parallelism 4), every guess costs an attacker real RAM, which makes GPU cracking expensive.
- A random 16-byte **salt** per password means identical passwords produce different hashes, so precomputed tables are useless.
- The output is a **PHC string** that records its own parameters. That enables **rehash-on-login**: `NeedsRehash` notices when the stored parameters are weaker than the current config, and `Login` re-hashes the password while it has the plain text.
- `Verify` compares in constant time.

Password rules live in `internal/platform/validate/validate.go`: 10 to 128 characters, containing letters plus a number or symbol. They follow NIST guidance: length matters more than complexity rules.

### 2. Logging in safely

`auth.Service.Login` (`internal/auth/service.go`) has several small but important details:

```go
u, err := s.repo.UserByEmail(ctx, s.pool, email)
if apperr.IsKind(err, apperr.KindNotFound) {
	s.hasher.dummyVerify(password) // equalise timing for unknown emails
	return nil, nil, errBadCredentials
}
if u.LockedUntil != nil && u.LockedUntil.After(s.now()) {
	return nil, nil, apperr.New(apperr.KindRateLimited, "account_locked", ...)
}
if err := s.hasher.Verify(password, u.PasswordHash); err != nil {
	_ = s.repo.RecordLoginFailure(ctx, s.pool, u.ID, s.MaxFailedLogins, s.LockDuration)
	...
	return nil, nil, errBadCredentials
}
```

- **Same error for "no such user" and "wrong password"**, so an attacker cannot enumerate registered emails.
- **A dummy hash verification** for unknown emails makes both paths take about the same time. Otherwise "unknown email" would answer measurably faster.
- **Account lockout**: after `MaxFailedLogins` (10) failures, the account is locked for `LockDuration` (15 minutes). Together with the IP rate limit on `/auth/*` (30 requests per minute), this slows credential stuffing.
- On success, a **session** is created in a transaction together with an audit-log row.

`ForgotPassword` also always succeeds, again so attackers cannot learn which emails exist.

### 3. Two tokens: short access JWT plus rotating refresh token

ADR-007 describes the design. `startSession` creates a row in `auth_sessions` and issues a pair:

| Token | Format | Lifetime | Stored where | Purpose |
|---|---|---|---|---|
| **Access token** | JWT signed with HS256 | 15 min (`ACCESS_TOKEN_TTL`) | `ss_access` cookie, HttpOnly, SameSite=Lax, path `/` | Sent with every API call |
| **Refresh token** | 32 random bytes (base64url), *opaque* | 30 days (`REFRESH_TOKEN_TTL`) | `ss_refresh` cookie, HttpOnly, SameSite=Strict, path `/api/v1/auth` | Only used to get a new pair |

The JWT carries `sub` (user ID), the role and `sid` (session ID). Verification (`internal/auth/token.go`) is strict:

```go
tok, err := jwt.ParseWithClaims(raw, &claims, func(tok *jwt.Token) (any, error) {
	return t.secret, nil
},
	jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
	jwt.WithIssuer(t.issuer),
	jwt.WithAudience("servicesphere-api"),
	jwt.WithExpirationRequired(),
	jwt.WithTimeFunc(t.now),
)
```

`WithValidMethods` pins the algorithm. That blocks the classic attack where a forged token says `"alg": "none"` or switches algorithms.

**The refresh token is stored only as a SHA-256 hash** (`HashToken`), so a database leak does not hand out working tokens. It is a random value rather than a JWT, so it can be revoked by deleting or flagging the row.

**Rotation with reuse detection.** Every refresh marks the old token as used and issues a new one. If an *already used* token comes back, either the real user or a thief holds a copy, and the server cannot tell which. So `Refresh` revokes the whole session:

```go
if rec.UsedAt != nil {
	reuse, reusedSession = true, rec.SessionID
	if err := s.repo.RevokeSession(ctx, tx, rec.SessionID, "refresh_token_reuse"); err != nil {
		return err
	}
	return audit.Write(ctx, tx, audit.Entry{... Action: "auth.refresh_reuse_detected", ...})
}
```

**Revoking a JWT before it expires.** A JWT is valid until it expires, so how does "log out everywhere" work within 15 minutes? The middleware also checks that the session is still active (`internal/auth/middleware.go`):

```go
p, err := m.tokens.Verify(raw)
if errors.Is(err, jwt.ErrTokenExpired) {
	// Clients refresh once on this code and retry (see docs/api/API_CONTRACT.md).
	return Principal{}, false, apperr.New(apperr.KindUnauthorized, "token_expired", ...)
}
if err != nil {
	return Principal{}, false, apperr.New(apperr.KindUnauthorized, "token_invalid", ...)
}
active, err := m.svc.SessionActive(r.Context(), p.SessionID)
...
if !active {
	return Principal{}, false, apperr.New(apperr.KindUnauthorized, "session_revoked", ...)
}
```

The three different 401 codes tell the client what to do next:

- `token_expired`: refresh once and retry.
- `token_invalid` (forged or tampered): sign in again.
- `session_revoked`: sign in again.

The API test `TestAccessTokenErrors` checks all three.

`SessionActive` caches the answer for 60 seconds under the key `sess:<id>` (chapter 08), so this check usually costs a cache hit, not a query. Revoking a session deletes the cache key (`forgetSessions`), so revocation takes effect at once on that instance.

Mobile or CLI clients can send `X-Client: api` to receive the refresh token in the JSON body instead of a cookie (`internal/auth/handler.go`), and then send `Authorization: Bearer <token>`.

### 4. Why HttpOnly cookies, and why CSRF protection

Tokens in `HttpOnly` cookies cannot be read by JavaScript, so an XSS bug cannot steal them. But browsers send cookies *automatically*, even on requests triggered by a malicious site. That is **CSRF** (cross-site request forgery).

ServiceSphere uses the **double-submit cookie** pattern (`auth.CSRF`):

```go
c, err := r.Cookie(CSRFCookie)
header := r.Header.Get(CSRFHeader)
if err != nil || c.Value == "" || header == "" || subtle.ConstantTimeCompare([]byte(c.Value), []byte(header)) != 1 {
	httpx.Error(w, r, apperr.New(apperr.KindForbidden, "csrf_failed", "Security check failed. Refresh the page and try again."))
	return
}
```

- The server sets a random `ss_csrf` cookie that is **readable** by JavaScript (not HttpOnly).
- The frontend copies its value into the `X-CSRF-Token` header on every write.
- A malicious site can make the browser *send* the cookie, but it cannot *read* it, so it cannot set the matching header.

The check is skipped for safe methods (`GET`, `HEAD`, `OPTIONS`), for `Bearer` requests (no cookies involved) and for requests that carry no auth cookies at all. `SameSite` cookies add a second layer of defence. The API test `TestCSRFRequiredForCookieAuthenticatedWrites` checks the missing-header and wrong-header cases.

### 5. Authorization: roles and ownership

**Role checks** happen at the router (`internal/server/router.go`):

```go
customerOnly := auth.RequireRole(auth.RoleCustomer)
providerOnly := auth.RequireRole(auth.RoleProvider)
adminOnly := auth.RequireRole(auth.RoleAdmin)
```

**Ownership checks** happen in the services, because only the service knows who owns a booking. For example `booking.Service.Get` returns **404** when the caller is neither the customer, the provider, nor an admin, and the assistant's `loadConversation` does the same. The booking service also hides the customer's phone and address from the provider until the booking is accepted (`decorate`).

The table-driven API test `TestRoleChecksAreEnforcedByTheServer` (`internal/server/server_test.go`) checks 22 role/URL combinations: anonymous → 401, wrong role → 403, right role → 200.

Registration only allows the `customer` and `provider` roles. Admins come from the seed data (threat A-E1 in the threat model). `cmd/seed` refuses to run when `APP_ENV=production`, because its demo accounts use a public password.

### 6. Other defences you will find in the code

| Threat | Defence | Where |
|---|---|---|
| SQL injection | Parameterised queries only | everywhere (`$1`, `$2`) |
| Price tampering | The price is read from the DB at booking time; the client never sends it | `booking.Service.Create` |
| Forged payment webhooks | HMAC-SHA256 over `"<timestamp>.<body>"`, 5-minute tolerance, constant-time `hmac.Equal` | `internal/payment/gateway.go` (`Sign`, `VerifySignature`) |
| Malicious uploads | File type detected from content (magic bytes), not from the file name; random file names | `internal/platform/storage/storage.go` |
| Privacy leaks in photos (GPS, device serials) | Metadata stripped before storing, without re-encoding: JPEG EXIF/XMP/IPTC/MPF/comment segments and any data after the end-of-image marker (only the orientation flag is kept); PNG text, time and eXIf chunks; WebP EXIF/XMP chunks. A malformed image is rejected with `invalid_image`. Tests: `TestStripJPEG`, `TestStripPNG`, `TestStripWebP`, `TestSaveStripsMetadata` | `internal/platform/storage/strip.go` |
| Information leaks in errors | Internal errors become a generic 500 with a request ID | `httpx.Error` |
| Secrets in logs | `redact` replaces password/token/cookie attributes | `internal/platform/logger/logger.go` |
| Clickjacking, MIME sniffing | `X-Frame-Options: DENY`, `nosniff`, CSP | `middleware.SecurityHeaders` |
| Weak production config | `config.Validate` refuses to start in production without a JWT secret of at least 32 characters and `COOKIE_SECURE=true`, and refuses the sandbox payment gateway unless `ALLOW_SANDBOX_PAYMENTS=true` (chapter 16) | `internal/platform/config/config.go` |
| Accountability | `audit_logs` rows for auth, booking, payment, admin and AI actions, with IP and request ID | `internal/audit/audit.go` |

The webhook test `TestPaymentWebhookSignatures` sends four bad signatures (empty, garbage, wrong secret, an hour old) and expects 401 for each.

## Why this design over alternatives

- **Server-side sessions only** (a random session ID looked up on every request) is simpler and instantly revocable, but it costs a DB or cache read per request. ServiceSphere's design is a hybrid: a stateless JWT plus a cached session check.
- **Long-lived JWTs in `localStorage`** are a common tutorial pattern. They can be stolen by any XSS and cannot be revoked. Avoid them.
- **RS256/JWKS** would let other services verify tokens without the secret. With one service, HS256 is simpler. The threat model lists RS256 as the upgrade path if the HS256 key is ever compromised.
- **bcrypt** is fine, but it is not memory-hard. Argon2id is the current OWASP recommendation.

## Common mistakes

- **Comparing secrets with `==`.** It can leak timing. Use `subtle.ConstantTimeCompare` or `hmac.Equal`.
- **Not pinning the JWT algorithm.**
- **Storing refresh tokens in plain text.**
- **Checking only the role and forgetting ownership** (an IDOR bug: "Insecure Direct Object Reference").
- **Different error messages** for "unknown email" and "wrong password".
- **Turning off CSRF because "we use JSON"**. Forms and `fetch` with `no-cors` can still send cookies.
- **Using the development JWT secret in production.** `config.Validate` exists to stop this.

## Try it yourself

1. Log in through the frontend and open the browser dev tools → Application → Cookies. Check the `HttpOnly`, `SameSite` and `Path` of `ss_access`, `ss_refresh` and `ss_csrf`.
2. Paste the `ss_access` value into a JWT decoder (offline) and find `sub`, `role`, `sid`, `exp`.
3. With `curl`, send a `POST` with the cookies but without `X-CSRF-Token` and confirm the `403 csrf_failed`.
4. Log in with a wrong password 10 times, then with the right one. Read the `account_locked` error.
5. Call `POST /auth/refresh` twice with the *same* old refresh token (`X-Client: api` makes this easier). What happens to the session?

## Self-check questions

1. Why is the refresh token opaque and hashed while the access token is a JWT?
2. How can a user be logged out within seconds even though their JWT is valid for 15 minutes?
3. Explain the double-submit CSRF pattern and why an attacker site cannot pass it.
4. Why does `Login` call `dummyVerify` for unknown emails?
5. What is the difference between a role check and an ownership check? Give one example of each in ServiceSphere.
