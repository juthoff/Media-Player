package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

const (
	// DefaultLifetime is how long a pairing attempt stays claimable.
	//
	// The contract asks for "minutes, not hours": a person is standing at the
	// device while this runs, and an attempt left open is an unauthenticated
	// route to a token for as long as it lasts.
	DefaultLifetime = 5 * time.Minute

	// MaxLifetime is the longest a pairing attempt may be configured to live.
	// Past this it stops being the short-lived thing the flow's safety rests on.
	// New refuses a longer configuration, and storage refuses to record a
	// longer attempt as well (#688), so this is storage.MaxPairingLifetime
	// rather than a second literal that could drift from it. The
	// clock-gone-backwards guard is each attempt's own created_at, not this
	// ceiling (#594, #674).
	MaxLifetime = storage.MaxPairingLifetime

	// DefaultPollInterval is how long a device waits between claim polls. It is
	// reported to the device, and polling faster than it is what the rate limit
	// answers.
	DefaultPollInterval = 5 * time.Second

	// DefaultMaxOpenAttempts bounds how many pairings may be in flight at once
	// across the whole server.
	//
	// A household pairs one device at a time, so sixteen is generous. This
	// bound alone is not sufficient on a LAN, where one machine can help
	// itself to as many source addresses as it likes — see
	// DefaultMaxOpenAttemptsPerAddressGroup, which raises the cost of reaching
	// this ceiling from one address to several groups, but does not remove the
	// ability outright; see issue #84 and storage.OpenLimits for the residual
	// this does not close.
	DefaultMaxOpenAttempts = 16

	// DefaultMaxOpenAttemptsPerAddressGroup bounds how many of those may share
	// one caller's address group — storage.OpenLimits.PerAddressGroup, keyed by
	// addrgroup.Key.
	//
	// Four rather than one, because a household legitimately pairs several
	// devices from the same LAN segment close together — a TV, a phone, a
	// tablet — and a cap of one would refuse the second while the first is
	// still being approved. Four is short of DefaultMaxOpenAttempts, which
	// bounds how many *groups* worth of flooding it takes to exhaust the
	// server-wide ceiling — several distinct source blocks rather than one
	// address's unlimited SLAAC rotation within a single block. It does not
	// bound how many groups exist: on the ordinary home LAN, where every
	// device shares one delegated /64, this is the household's own ceiling
	// and a flooding device inside it can still deny pairing to the rest —
	// see storage.OpenLimits for why that residual is accepted rather than
	// hidden, and Issue for the operator's way around it.
	DefaultMaxOpenAttemptsPerAddressGroup = 4

	// codeAttempts is how many times a colliding user code is regenerated before
	// the attempt is given up on.
	//
	// The contract requires generation to retry on collision. Three is far more
	// than enough: with the cap above, at most sixteen codes are outstanding out
	// of a trillion, so a first collision is already a once-in-a-lifetime event
	// and a third in a row is a broken entropy source rather than bad luck.
	codeAttempts = 3

	// seenInterval is how stale a device's last-seen timestamp is allowed to get
	// before it is written again.
	//
	// The index has a single writer connection and a scan can hold it, so a write
	// per authenticated request would put every page load behind whatever the
	// scanner is doing. The field exists so an operator can spot a device that
	// has gone quiet for days; five minutes of staleness costs that nothing.
	seenInterval = 5 * time.Minute
)

// Options configures New.
type Options struct {
	// DB is the open index. Required.
	DB *storage.DB
	// Logger records approvals, revocations and refused claims. Required.
	Logger *slog.Logger
	// AdminToken is the bootstrap credential the administration routes take. It
	// may be empty, in which case those routes refuse every request; see New.
	//
	// A plain string rather than a config.Secret, so that this package does not
	// depend on where its configuration came from — the same seam
	// streaming.Options draws for its signing key, unwrapped by cmd/mediaserver
	// at the one call site where Reveal is visible in a diff.
	AdminToken string
	// Lifetime is how long a pairing attempt stays claimable. Zero means
	// DefaultLifetime; negative, not a whole number of seconds (#692), or
	// longer than MaxLifetime is an error rather than a value New clamps — a
	// deployment that asked for an hour should be told it cannot have one, not
	// given thirty minutes and no explanation.
	Lifetime time.Duration
	// PollInterval is what a polling device is told to wait. Zero means
	// DefaultPollInterval; negative is an error, since it reaches the device as
	// the interval it is asked to honour.
	PollInterval time.Duration
	// MaxOpenAttempts bounds concurrently-open attempts. Zero means
	// DefaultMaxOpenAttempts; negative means unbounded, which is for tests.
	MaxOpenAttempts int
	// MaxOpenAttemptsPerAddressGroup bounds how many of those may share one
	// caller's address group. Zero means
	// DefaultMaxOpenAttemptsPerAddressGroup; negative means unbounded, which
	// is for tests exercising MaxOpenAttempts in isolation.
	MaxOpenAttemptsPerAddressGroup int
	// Now is the clock every expiry is minted and checked against. Nil means
	// time.Now.
	Now func() time.Time
}

// Service is the whole device-credential lifecycle: issuing tokens through the
// pairing flow, checking the ones presented, and ending them.
//
// The two halves are one type because they are one set of secrets. A flow that
// issued tokens nothing checked would be theatre, and a check with no issuer
// would have nothing to accept.
//
// It is safe for concurrent use. Every field but seen is set once by New and
// never written again — the rule api.Server and streaming.Streamer both
// document — and seen guards itself with a mutex.
type Service struct {
	// db is the index devices and attempts are stored in.
	db *storage.DB
	// logger records what happens to a credential, and never a credential.
	logger *slog.Logger
	// adminToken is the configured bootstrap credential, empty when none is set.
	adminToken string
	// lifetime is how long an attempt stays claimable.
	lifetime time.Duration
	// pollInterval is what a polling device is told to wait.
	pollInterval time.Duration
	// maxOpenAttempts bounds concurrently-open attempts.
	maxOpenAttempts int
	// maxOpenAttemptsPerAddressGroup bounds how many of those may share one
	// caller's address group.
	maxOpenAttemptsPerAddressGroup int
	// now is the clock.
	now func() time.Time
	// seen throttles the last-seen write. See seenInterval.
	seen *seenTracker
}

// New returns a Service ready to use.
//
// An empty admin token is accepted rather than refused, and that is a deliberate
// choice about where a misconfigured deployment fails. The add-on supervisor
// restarts a container that exits, so refusing to build here would turn a
// missing variable into a restart loop and take browsing away from a household
// that could still browse. It fails closed instead: every administration route
// answers 401, so nothing can be approved and therefore nothing can pair. What
// already works keeps working.
//
// The empty token is checked for rather than compared against, because an empty
// configured value would otherwise be satisfied by an empty presented one —
// which is to say by any request at all with a bearer header the server never
// looks at closely. That is the same failure the streaming package refuses for
// an empty signing key, and for the same reason.
func New(opts Options) (*Service, error) {
	if opts.DB == nil {
		return nil, errors.New("auth: an index is required")
	}
	if opts.Logger == nil {
		return nil, errors.New("auth: a logger is required")
	}

	lifetime := opts.Lifetime
	if lifetime == 0 {
		lifetime = DefaultLifetime
	}
	// The rule storage enforces on every write, applied here so a bad
	// configuration fails at startup; see storage.ValidPairingLifetime (#695).
	if !storage.ValidPairingLifetime(lifetime) {
		return nil, fmt.Errorf(
			"auth: pairing lifetime %s must be a whole number of seconds, from %s to %s",
			lifetime, time.Second, MaxLifetime)
	}

	pollInterval := opts.PollInterval
	if pollInterval == 0 {
		pollInterval = DefaultPollInterval
	}
	// A whole number of seconds, and at least one. The contract carries this to
	// the device as an integer `pollIntervalSeconds`, so a fractional value is
	// truncated on the way out and anything under a second reaches the device as
	// zero — an instruction to poll as fast as it can, against the rate limit that
	// exists to stop exactly that.
	if pollInterval < time.Second || pollInterval%time.Second != 0 {
		return nil, fmt.Errorf(
			"auth: poll interval %s must be a whole number of seconds, at least one", pollInterval)
	}

	maxOpen := opts.MaxOpenAttempts
	if maxOpen == 0 {
		maxOpen = DefaultMaxOpenAttempts
	}

	maxOpenPerGroup := opts.MaxOpenAttemptsPerAddressGroup
	if maxOpenPerGroup == 0 {
		maxOpenPerGroup = DefaultMaxOpenAttemptsPerAddressGroup
	}

	now := opts.Now
	if now == nil {
		now = time.Now
	}

	return &Service{
		db:                             opts.DB,
		logger:                         opts.Logger,
		adminToken:                     opts.AdminToken,
		lifetime:                       lifetime,
		pollInterval:                   pollInterval,
		maxOpenAttempts:                maxOpen,
		maxOpenAttemptsPerAddressGroup: maxOpenPerGroup,
		now:                            now,
		seen:                           newSeenTracker(),
	}, nil
}

// Session is an open pairing attempt as the device that opened it sees it: the
// two codes, and when they stop working.
//
// This is the only time either code exists outside a hash. Nothing logs a
// Session, and the response that carries one is the last the server knows of
// them.
type Session struct {
	// UserCode is the code to display, hyphenated for a person to read aloud.
	UserCode string
	// DeviceCode is the code to keep and send to Claim.
	DeviceCode string
	// ExpiresAt is when both stop being accepted.
	ExpiresAt time.Time
	// PollInterval is how long to wait between claims.
	PollInterval time.Duration
}

// StartRequest is what a device presents to open a pairing attempt — the
// argument to Start.
//
// A parameter object rather than two positional strings for the reason
// ClaimRequest is one (#581, #672): a name and an address are both strings, and
// a transposed call would still compile, record the name as the opening
// address and leave every later claim refused as ErrUnknownAttempt, while the
// device list showed an address as the device's name.
type StartRequest struct {
	// DeviceName is what the device calls itself, as the device list will show
	// it once the attempt is claimed.
	DeviceName string
	// Addr is the address the request came from, api's pairingAddr answer — the
	// derivation Claim will compare against and the cap will group by; see
	// Start.
	Addr string
}

// Start opens a pairing attempt for a device calling itself req.DeviceName,
// from req.Addr.
//
// It mints both codes, stores a hash of each and returns the pair. A user code
// that collides with an open attempt's is regenerated rather than reported: the
// contract requires that, and the collision is detected by the unique index
// rather than by a preceding read, which is what makes two concurrent calls
// safe.
//
// req.Addr is recorded against the attempt and Claim later requires an exact
// match against it — see issue #83. It is the caller's job to derive the
// address the same way for both calls; this package does not read a request
// itself. req.Addr also decides which address group this attempt counts
// against for DefaultMaxOpenAttemptsPerAddressGroup — see issue #84.
//
// ErrTooManyAttempts reports either cap the attempt would have exceeded, the
// household's own ceiling or one address group's share of it, without saying
// which — see storage.OpenLimits. Nothing else here is a refusal.
func (s *Service) Start(ctx context.Context, req StartRequest) (Session, error) {
	now := s.now()
	// Minted once: only the user code is retried below, and storage reports every
	// unique violation on the insert as ErrCodeTaken whichever column collided.
	deviceCode := newSecret()

	for range codeAttempts {
		userCode := newUserCode()

		attempt, err := s.db.PairingAttempts().Open(ctx, storage.NewPairingAttempt{
			DeviceName:     req.DeviceName,
			UserCodeHash:   hash(userCode),
			DeviceCodeHash: hash(deviceCode),
			Lifetime:       s.lifetime,
			OpenAddr:       req.Addr,
		}, storage.OpenLimits{
			Global:          s.maxOpenAttempts,
			PerAddressGroup: s.maxOpenAttemptsPerAddressGroup,
		}, now)

		switch {
		case errors.Is(err, storage.ErrCodeTaken):
			continue
		case errors.Is(err, storage.ErrTooManyAttempts):
			// Both configured ceilings logged as context, not as a diagnosis:
			// storage reports one undifferentiated sentinel for either, so
			// this line cannot say which one a given refusal hit, only what
			// they currently are. Distinguishing them would need storage to
			// return which count it matched, which nothing here asks it for.
			s.logger.WarnContext(ctx, "refused a pairing attempt: too many are already open",
				"max", s.maxOpenAttempts, "maxPerAddressGroup", s.maxOpenAttemptsPerAddressGroup)
			return Session{}, ErrTooManyAttempts
		case err != nil:
			return Session{}, err
		}

		s.logger.InfoContext(ctx, "a device asked to pair", "attempt", attempt.ID)
		return Session{
			UserCode:     formatUserCode(userCode),
			DeviceCode:   deviceCode,
			ExpiresAt:    attempt.ExpiresAt,
			PollInterval: s.pollInterval,
		}, nil
	}
	// Every generated code collided. The count and the cap say what happened
	// without naming a code.
	return Session{}, fmt.Errorf("auth: could not mint an unused pairing code in %d attempts", codeAttempts)
}

// Issued is a pairing attempt an operator opened on a device's behalf: already
// approved, so the device's first claim collects its token.
//
// As with Session, this is the only time DeviceCode exists outside a hash, and
// nothing logs an Issued.
type Issued struct {
	// DeviceCode is the code to hand to the new device for it to send to Claim.
	DeviceCode string
	// ExpiresAt is when it stops being accepted.
	ExpiresAt time.Time
	// Device is the device the token will be issued to, so the operator can
	// revoke it before it is ever claimed.
	Device library.Device
}

// IssueRequest is what an operator presents to open an already-approved
// pairing attempt on a device's behalf — the argument to Issue.
//
// A parameter object for the same reason StartRequest is one (#672). It is a
// separate type because its Addr means something else: the operator's address,
// which binds nothing.
type IssueRequest struct {
	// DeviceName is the name the new device will be listed under, as the
	// operator gave it.
	DeviceName string
	// Addr is the address the operator's request came from, api's pairingAddr
	// answer. It is recorded and binds nothing: the operator is never the
	// device that claims the code (#362). See storage.PairingRepo.Issue.
	Addr string
}

// Issue opens an already-approved pairing attempt for a device calling itself
// req.DeviceName, on behalf of an operator calling from req.Addr.
//
// It exists for the case Start cannot serve (issue #362): on a home LAN whose
// devices share one /64, a flood can hold every slot either cap allows and
// nothing at the address layer tells it apart from the household. The caller
// has already proved it holds the admin token, so neither cap applies to the
// attempt and neither counts it, and Claim accepts its code from any address —
// the operator asking is not the device that will redeem it.
//
// That makes the returned code a bearer credential until it is claimed or
// expires, which is the same short lifetime a Start attempt has. Revoking the
// returned device withdraws it sooner.
//
// There is no retry: no user code is shown for this attempt, so the one stored
// is a throwaway 128-bit secret that cannot collide in practice.
func (s *Service) Issue(ctx context.Context, req IssueRequest) (Issued, error) {
	now := s.now()
	deviceCode := newSecret()

	attempt, device, err := s.db.PairingAttempts().Issue(ctx, storage.NewPairingAttempt{
		DeviceName:     req.DeviceName,
		UserCodeHash:   hash(newSecret()),
		DeviceCodeHash: hash(deviceCode),
		Lifetime:       s.lifetime,
		OpenAddr:       req.Addr,
	}, now)
	if err != nil {
		return Issued{}, err
	}

	s.logger.InfoContext(ctx, "an administrator issued a pairing attempt",
		"attempt", attempt.ID, "device", device.ID)
	return Issued{DeviceCode: deviceCode, ExpiresAt: attempt.ExpiresAt, Device: device}, nil
}

// Pending is what a device is told while its attempt waits for approval.
type Pending struct {
	// ExpiresAt is when the attempt stops being claimable, unchanged from Start.
	ExpiresAt time.Time
	// PollInterval is how long to wait before asking again.
	PollInterval time.Duration
}

// Pending reports what a device polling an unapproved attempt should be told.
//
// It exists as a second call rather than as a payload on Claim's refusal so that
// the write path stays one conditional statement with nothing else riding on it.
// The read that follows can go stale — the attempt can expire between the two —
// and that is handled rather than raced: this answers ErrUnknownAttempt, and the
// caller renders the 404 it would have rendered a moment later anyway.
func (s *Service) Pending(ctx context.Context, deviceCode string) (Pending, error) {
	attempt, err := s.db.PairingAttempts().Pending(ctx, hash(deviceCode), s.now())
	if errors.Is(err, storage.ErrNotFound) {
		return Pending{}, ErrUnknownAttempt
	}
	if err != nil {
		return Pending{}, err
	}
	return Pending{ExpiresAt: attempt.ExpiresAt, PollInterval: s.pollInterval}, nil
}

// ClaimRequest is what a device presents to collect its token — the argument
// to Claim.
//
// A parameter object rather than two positional strings, because one is a live
// secret and the other an address, and nothing about a string tells them apart:
// a transposed call would still compile and would surface only as every claim
// refused, in exactly the path #83 hardened (#581). It mirrors
// storage.ClaimAttempt, which closed the same risk one layer down (#358).
type ClaimRequest struct {
	// DeviceCode is the code the device kept from Start or Issue, as presented.
	// It is hashed before it is looked up and never logged.
	DeviceCode string
	// Addr is the address the claiming request came from, api's pairingAddr
	// answer — the same derivation Start recorded, or a bound attempt is
	// refused.
	Addr string
}

// Claim collects the device token for an approved attempt, exactly once, for
// the caller at req.Addr.
//
// The attempt is consumed by the write that succeeds, so the token is issued to
// the first caller presenting the code and to no other. It returns the token and
// the device it belongs to; the server keeps only a hash, so this return value
// is the only copy that will ever exist.
//
// req.Addr must match what Start recorded for this attempt, once it is approved,
// or the claim is refused exactly like an unknown code — see issue #83 and
// storage.PairingRepo.Claim for why binding it this way closes a captured
// code's replay window without adding a distinguishable answer. That closes
// the window for an observer with no way onto the opening address's path; one
// already capable of ARP or NDP spoofing on the LAN segment can still
// complete a claim from an address indistinguishable from the real device's.
// An attempt still awaiting approval answers ErrPendingApproval from any
// address; the binding takes effect where the token is handed over, not on
// every poll. An attempt from Issue is not bound at all: the operator's
// address it recorded is never the claiming device's (issue #362).
//
// ErrPendingApproval means keep polling. ErrUnknownAttempt covers a code that
// was never issued, one that expired, an approved one claimed from the wrong
// address, and one already claimed — indistinguishably from each other.
func (s *Service) Claim(ctx context.Context, req ClaimRequest) (string, library.Device, error) {
	now := s.now()
	token := newSecret()

	device, err := s.db.PairingAttempts().Claim(ctx, storage.ClaimAttempt{
		DeviceCodeHash: hash(req.DeviceCode),
		TokenHash:      hash(token),
		Addr:           req.Addr,
	}, now)
	switch {
	case errors.Is(err, storage.ErrPendingApproval):
		return "", library.Device{}, ErrPendingApproval
	case errors.Is(err, storage.ErrNotFound):
		// Worth a line, as the contract asks: a claim arriving for an attempt
		// that is not there is either a device that waited too long or somebody
		// working through codes, and neither is visible any other way. The code
		// is not logged — it is live until it expires, and this is the one place
		// that would be tempted to record it.
		//
		// Since #83 a device that changed address mid-pairing lands here too,
		// indistinguishably from a captured code claimed by someone else — it
		// has to re-pair, same as either of those.
		s.logger.WarnContext(ctx, "refused a pairing claim: no matching open attempt")
		return "", library.Device{}, ErrUnknownAttempt
	case err != nil:
		return "", library.Device{}, err
	}

	s.logger.InfoContext(ctx, "a device collected its token", "device", device.ID)
	return token, device, nil
}

// Approve turns a waiting attempt into an issued credential, naming it by the
// code the device is displaying.
//
// The code is normalised before it is looked up — upper-cased, spaces and
// hyphens removed — so a person retyping what they read succeeds whichever way
// they space it. It returns the device the token will be issued to, so a
// mis-approval can be revoked before that device ever polls.
//
// Approving does not issue anything on its own: the token is minted for whoever
// presents the matching device code, so approving a code read off the wrong
// screen pairs the wrong device.
func (s *Service) Approve(ctx context.Context, userCode string) (library.Device, error) {
	return s.approve(ctx, userCode, nil)
}

// ApproveAs approves the attempt the code names exactly as Approve does, and
// records approver, the Home Assistant user the request came from, on the
// device it mints (ADR 0038).
//
// Whether approver is who they say is not decided here: internal/api believes
// the identity only from an identity proxy, and this records what it was
// handed.
func (s *Service) ApproveAs(ctx context.Context, userCode string, approver library.HomeAssistantUser) (library.Device, error) {
	return s.approve(ctx, userCode, &approver)
}

// approve is Approve and ApproveAs: approver is nil for the admin token's
// approval. The code is normalised and hashed here, once, for both.
func (s *Service) approve(ctx context.Context, userCode string, approver *library.HomeAssistantUser) (library.Device, error) {
	now := s.now()
	codeHash := hash(normalizeUserCode(userCode))

	var (
		device library.Device
		err    error
	)
	if approver == nil {
		device, err = s.db.PairingAttempts().Approve(ctx, codeHash, now)
	} else {
		device, err = s.db.PairingAttempts().ApproveBy(ctx, codeHash, *approver, now)
	}
	if err != nil {
		return library.Device{}, s.userCodeError(ctx, err, "refused a pairing approval: no matching open attempt")
	}

	logArgs := []any{"device", device.ID}
	if approver != nil {
		// The Home Assistant id, not the name: the id is what an operator can
		// match against Home Assistant's own user list, and it is not text a
		// user chose.
		logArgs = append(logArgs, "homeAssistantUser", approver.UserID)
	}
	s.logger.InfoContext(ctx, "a pairing attempt was approved", logArgs...)
	return device, nil
}

// Preview returns the waiting attempt the code names, without approving it, so
// an approver can check the device's name before calling Approve (ADR 0038).
//
// The code is normalised and hashed as Approve does it, and the answers are
// Approve's: ErrUnknownAttempt, ErrAmbiguousCode or ErrAlreadyResolved. Nothing
// is logged on success, since nothing changed.
func (s *Service) Preview(ctx context.Context, userCode string) (library.PairingAttempt, error) {
	attempt, err := s.db.PairingAttempts().PreviewByUserCode(ctx, hash(normalizeUserCode(userCode)), s.now())
	if err != nil {
		return library.PairingAttempt{}, s.userCodeError(ctx, err, "refused a pairing preview: no matching open attempt")
	}
	return attempt, nil
}

// userCodeError translates what storage answers about a user code into this
// package's errors, for Approve, ApproveAs and Preview alike, so the three
// cannot tell a caller different things about the same code. A miss is logged
// with missLog, since it is the one answer an operator may want to connect to a
// mistyped code; anything unrecognised is returned as it is.
func (s *Service) userCodeError(ctx context.Context, err error, missLog string) error {
	switch {
	case errors.Is(err, storage.ErrNotFound):
		s.logger.WarnContext(ctx, missLog)
		return ErrUnknownAttempt
	case errors.Is(err, storage.ErrAmbiguousCode):
		return ErrAmbiguousCode
	case errors.Is(err, storage.ErrConflict):
		return ErrAlreadyResolved
	default:
		return err
	}
}

// List returns every device holding a token, newest first, including one
// approved a moment ago whose token has not been collected yet.
func (s *Service) List(ctx context.Context) ([]library.Device, error) {
	return s.db.Devices().List(ctx)
}

// Revoke ends a device's token, so it stops being accepted on the next request
// that presents it. It answers ErrUnknownDevice for a device that is not there.
//
// It reaches an approved-but-unclaimed device too, which is what makes an
// approval undoable: the attempt waiting on that device goes with it, so an undo
// does not leave something still claimable. The same holds for the device Issue
// returns, which is how an operator withdraws an issued code before it is
// claimed.
//
// Revocation does not reach a stream URL already signed for that device. Those
// carry their own signature and are checked against the signing key rather than
// against the device, so every URL it minted stays good for up to its remaining
// lifetime, capped at an hour.
func (s *Service) Revoke(ctx context.Context, id string) error {
	err := s.db.Devices().Revoke(ctx, id)
	if errors.Is(err, storage.ErrNotFound) {
		return ErrUnknownDevice
	}
	if err != nil {
		return err
	}

	s.seen.forget(id)
	s.logger.InfoContext(ctx, "a device was revoked", "device", id)
	return nil
}

// Device resolves a presented bearer token to the device holding it.
//
// The token is hashed and the hash looked up, so the work is one indexed read
// whatever the token is and nothing is compared candidate by candidate. An empty
// token is refused before the index is touched: it cannot be a valid credential,
// and hashing it would make an unauthenticated request cost a query.
//
// It also records that the device has been seen, at most once every
// seenInterval — see seenTracker. That write is best-effort: the request has
// already been authenticated, and failing it because a timestamp could not be
// updated would turn a busy writer into an outage.
func (s *Service) Device(ctx context.Context, token string) (library.Device, error) {
	if token == "" {
		return library.Device{}, ErrUnauthenticated
	}

	device, err := s.db.Devices().ByToken(ctx, hash(token))
	if errors.Is(err, storage.ErrNotFound) {
		return library.Device{}, ErrUnauthenticated
	}
	if err != nil {
		return library.Device{}, err
	}

	now := s.now()
	if s.seen.due(device.ID, device.LastSeenAt, now) {
		if err := s.db.Devices().Seen(ctx, device.ID, now); err != nil {
			s.logger.WarnContext(ctx, "could not record a device's last request",
				"device", device.ID, "error", err)
		}
	}
	return device, nil
}

// Admin checks a presented bearer token against the configured admin token.
//
// It refuses everything when none is configured, which is the fail-closed half
// of New's decision to start without one. The comparison is constant-time and
// over digests, so neither the token's length nor how far along a guess first
// diverged is observable from the outside.
func (s *Service) Admin(token string) error {
	if s.adminToken == "" {
		return ErrNoAdminToken
	}
	if token == "" || !equal(token, s.adminToken) {
		return ErrUnauthenticated
	}
	return nil
}

// seenTracker remembers when each device's last-seen timestamp was last written,
// so that the write happens about once per seenInterval per device rather than
// once per request.
//
// In memory rather than in the index because it is a throttle rather than a
// fact: losing it on a restart costs one extra write per device, and keeping it
// in the index would need the very write it exists to avoid.
type seenTracker struct {
	// mu guards written. This is the one piece of mutable state in the package,
	// and it is why Service can be shared across every request goroutine while
	// every other field stays write-once.
	mu sync.Mutex
	// written maps a device identifier to when its timestamp was last stored.
	written map[string]time.Time
}

// newSeenTracker returns an empty tracker.
func newSeenTracker() *seenTracker {
	return &seenTracker{written: make(map[string]time.Time)}
}

// due reports whether a device's last-seen timestamp should be written now, and
// records that it is about to be.
//
// stored is what the index holds, which is what makes the first request after a
// restart write immediately rather than waiting out an interval this process has
// no memory of.
func (t *seenTracker) due(id string, stored *time.Time, now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()

	last, tracked := t.written[id]
	if !tracked {
		if stored == nil {
			t.written[id] = now
			return true
		}
		last = *stored
	}
	if now.Sub(last) < seenInterval {
		return false
	}
	t.written[id] = now
	return true
}

// forget drops a device from the tracker, so a revoked device leaves nothing
// behind. Without it the map would grow by one entry per device ever paired,
// which on a household server is small but is still a leak with no upper bound.
func (t *seenTracker) forget(id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.written, id)
}
