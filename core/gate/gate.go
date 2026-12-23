package gate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
)

// Allow is what an agent principal may propose.
type Allow struct{ Actions []Kind }

// Config sets up a Gate.
type Config struct {
	Actions    []ActionKind
	Principals map[string]Allow // agent principal ID -> what it may propose
	TTL        time.Duration    // zero: DefaultTTL
}

// Gate decides what happens to a proposal and carries out an approved one.
type Gate struct {
	store Store
	clock Clock
	kinds map[Kind]ActionKind
	allow map[string]Allow
	ttl   time.Duration
	// completeBackoff are the waits before the second and third attempt to record a result.
	completeBackoff []time.Duration
}

// completeAttempts is how many times carryOut tries to record a result.
const completeAttempts = 3

// New builds a gate. It fails on two action kinds of one name, or an Allow naming an unknown kind.
func New(store Store, clk Clock, cfg Config) (*Gate, error) {
	kinds := map[Kind]ActionKind{}
	for _, a := range cfg.Actions {
		if _, dup := kinds[a.Name()]; dup {
			return nil, fmt.Errorf("duplicate action kind %q", a.Name())
		}
		kinds[a.Name()] = a
	}
	for id, allow := range cfg.Principals {
		if strings.TrimSpace(id) == "" {
			return nil, ErrNoPrincipal
		}
		for _, k := range allow.Actions {
			if _, ok := kinds[k]; !ok {
				return nil, fmt.Errorf("principal %q may propose unknown action kind %q", id, k)
			}
		}
	}
	ttl := cfg.TTL
	if ttl == 0 {
		ttl = DefaultTTL
	}
	return &Gate{store: store, clock: clk, kinds: kinds, allow: maps.Clone(cfg.Principals), ttl: ttl,
		completeBackoff: []time.Duration{100 * time.Millisecond, 400 * time.Millisecond}}, nil
}

// Propose records a proposal from an agent. It returns the intervention the store now holds:
// pending a person's decision, or denied with the reason in Outcome. The same proposer and
// client key return the existing intervention. ErrInvalid is for a proposal that cannot be stored.
func (g *Gate) Propose(ctx context.Context, by Principal, p Proposal) (Intervention, error) {
	ctx, span := startSpan(ctx, "gate.propose",
		attribute.String(attrKind, string(p.Kind)), attribute.String(attrSubjectKind, p.Subject.Kind),
		attribute.String(attrProposedBy, by.ID))
	iv, err := g.propose(ctx, by, p)
	endSpan(span, iv, err)
	return iv, err
}

func (g *Gate) propose(ctx context.Context, by Principal, p Proposal) (Intervention, error) {
	if err := needPrincipal(by); err != nil {
		return Intervention{}, err
	}
	if _, listed := g.allow[by.ID]; by.Role != RoleAgent || !listed {
		return Intervention{}, ErrNotAgent
	}
	if err := validShape(p); err != nil {
		return Intervention{}, err
	}
	if err := g.store.ExpireDue(ctx, g.clock.Now()); err != nil {
		return Intervention{}, err
	}
	if existing, found, err := g.existing(ctx, by.ID, p); found || err != nil {
		return existing, err
	}
	iv := g.newIntervention(by.ID, p)
	if reason := g.denial(by.ID, p); reason != "" {
		return g.storeDenied(ctx, iv, reason)
	}
	anchored, err := g.kinds[p.Kind].Anchor(ctx, p)
	switch {
	case errors.Is(err, ErrSubjectNotFound), errors.Is(err, ErrMoveRefused):
		return g.storeDenied(ctx, iv, err.Error())
	case err != nil:
		return Intervention{}, err
	}
	iv.Args = maps.Clone(anchored.Args)
	return g.admit(ctx, iv)
}

// admit stores an anchored proposal: denied when its subject already has a pending intervention,
// pending otherwise.
func (g *Gate) admit(ctx context.Context, iv Intervention) (Intervention, error) {
	if _, found, err := g.store.PendingFor(ctx, iv.Subject); err != nil {
		return Intervention{}, err
	} else if found {
		return g.storeDenied(ctx, iv, ErrPendingExists.Error())
	}
	return g.create(ctx, iv)
}

// existing is the intervention the proposer already made under the proposal's client key. A key
// that names another kind, subject, arguments or expectations is invalid: a retry repeats a
// proposal, it does not change it. The reason and evidence are not compared, since a retried model
// run rewrites them. A denied row keeps no anchored arguments, so it is compared on kind and
// subject only.
func (g *Gate) existing(ctx context.Context, proposer string, p Proposal) (Intervention, bool, error) {
	iv, found, err := g.store.ByKey(ctx, proposer, p.ClientKey)
	if err != nil || !found {
		return Intervention{}, false, err
	}
	sent := Intervention{Kind: p.Kind, Subject: p.Subject, Args: p.Args, Expect: p.Expect, RequestHash: requestHash(p)}
	if !sameProposal(iv, sent, iv.Status == StatusDenied) {
		return Intervention{}, false, errKeyReused
	}
	return iv, true, nil
}

// sameProposal says whether the stored intervention is a repeat of other: the same kind and
// subject and, unless kindAndSubjectOnly (a denied row keeps no anchored arguments), the same
// request. Rows with a RequestHash compare by it, as Anchor may have changed their arguments;
// a row stored before it existed compares its arguments.
func sameProposal(stored, other Intervention, kindAndSubjectOnly bool) bool {
	if stored.Kind != other.Kind || stored.Subject != other.Subject {
		return false
	}
	switch {
	case kindAndSubjectOnly:
		return true
	case stored.RequestHash != "" && other.RequestHash != "":
		return stored.RequestHash == other.RequestHash
	}
	return sameRequest(stored, other)
}

// sameRequest says whether the two interventions hold the same arguments and expectations.
// Arguments are compared as JSON, which sorts map keys and reads a stored number as the proposal's.
func sameRequest(stored, other Intervention) bool {
	a, errA := json.Marshal(stored.Args)
	b, errB := json.Marshal(other.Args)
	if errA != nil || errB != nil {
		return false
	}
	return bytes.Equal(normalizeEmpty(a), normalizeEmpty(b)) && maps.Equal(stored.Expect, other.Expect)
}

// requestHash fingerprints the proposal's arguments and expectations as sent: the SHA-256 in hex
// of their normalised JSON. It is "" when they cannot be encoded.
func requestHash(p Proposal) string {
	args, errArgs := json.Marshal(p.Args)
	expect, errExpect := json.Marshal(p.Expect)
	if errArgs != nil || errExpect != nil {
		return ""
	}
	sum := sha256.Sum256(append(append(normalizeEmpty(args), 0), normalizeEmpty(expect)...))
	return hex.EncodeToString(sum[:])
}

// normalizeEmpty reads a nil map ("null") as an empty one ("{}").
func normalizeEmpty(raw []byte) []byte {
	if string(raw) == "null" {
		return []byte("{}")
	}
	return raw
}

var errKeyReused = invalid("client key already used for another proposal")

func (g *Gate) newIntervention(proposer string, p Proposal) Intervention {
	now := g.clock.Now().UTC()
	return Intervention{
		ID: uuid.New(), Kind: p.Kind, Subject: p.Subject, Reason: p.Reason,
		Evidence: slices.Clone(p.Evidence), Expect: maps.Clone(p.Expect),
		Status: StatusPending, ProposedBy: proposer, ClientKey: p.ClientKey,
		CreatedAt: now, ExpiresAt: now.Add(g.ttl), RequestHash: requestHash(p),
	}
}

// denial says why the gate refuses the proposal at once, or "": an unknown kind, a kind the
// proposer may not propose, bounds, and the kind's own check.
func (g *Gate) denial(proposer string, p Proposal) string {
	kind, known := g.kinds[p.Kind]
	if !known {
		return fmt.Sprintf("unknown action kind %q", p.Kind)
	}
	if why := g.notAllowed(proposer, p.Kind); why != "" {
		return why
	}
	if why := bounds(p); why != "" {
		return why
	}
	return kind.Check(p)
}

// notAllowed says why the proposer may not propose kind, or "".
func (g *Gate) notAllowed(proposer string, kind Kind) string {
	if !slices.Contains(g.allow[proposer].Actions, kind) {
		return fmt.Sprintf("action kind %q not allowed for this agent", kind)
	}
	return ""
}

// storeDenied keeps a refused proposal so the history shows it. Its text is scrubbed and cut to
// the limits, and it keeps arguments only when the kind's check and anchoring passed.
func (g *Gate) storeDenied(ctx context.Context, iv Intervention, reason string) (Intervention, error) {
	now := g.clock.Now().UTC()
	iv.Reason = scrubbedReason(iv.Reason)
	iv.Evidence = scrubbedEvidence(iv.Evidence)
	iv.Expect = scrubbedExpect(iv.Expect)
	iv.Status, iv.Outcome, iv.DecidedBy, iv.DecidedAt = StatusDenied, Cut(Scrub(reason), MaxOutcomeLen), "gate", &now
	return g.create(ctx, iv)
}

// create stores iv. A race on the client key returns the winner; a race for the subject's
// pending slot turns a pending proposal into a denied one.
func (g *Gate) create(ctx context.Context, iv Intervention) (Intervention, error) {
	err := g.store.Create(ctx, iv)
	switch {
	case err == nil:
		return iv, nil
	case errors.Is(err, ErrDuplicateKey):
		return g.winner(ctx, iv, err)
	case errors.Is(err, ErrPendingExists) && iv.Status == StatusPending:
		return g.storeDenied(ctx, iv, ErrPendingExists.Error())
	}
	return Intervention{}, err
}

// winner is the intervention that took iv's client key first.
// It must repeat iv, as existing requires of a retry, or the key was reused. A denied row holds
// no anchored arguments, so when either is denied they are compared on kind and subject only.
func (g *Gate) winner(ctx context.Context, iv Intervention, cause error) (Intervention, error) {
	existing, found, err := g.store.ByKey(ctx, iv.ProposedBy, iv.ClientKey)
	switch {
	case err != nil:
		return Intervention{}, err
	case !found:
		return Intervention{}, cause
	case !sameProposal(existing, iv, iv.Status == StatusDenied || existing.Status == StatusDenied):
		return Intervention{}, errKeyReused
	}
	return existing, nil
}

// Get returns one intervention, with expiry applied.
func (g *Gate) Get(ctx context.Context, id uuid.UUID) (Intervention, error) {
	if err := g.store.ExpireDue(ctx, g.clock.Now()); err != nil {
		return Intervention{}, err
	}
	return g.store.Get(ctx, id)
}

// List returns interventions, newest first, with expiry applied. A Limit outside 1..MaxList is MaxList.
func (g *Gate) List(ctx context.Context, f Filter) ([]Intervention, error) {
	if f.Limit < 1 || f.Limit > MaxList {
		f.Limit = MaxList
	}
	if err := g.store.ExpireDue(ctx, g.clock.Now()); err != nil {
		return nil, err
	}
	return g.store.List(ctx, f)
}

// Reject records a person's no. The note says why and is required.
func (g *Gate) Reject(ctx context.Context, id uuid.UUID, by Principal, note string) (Intervention, error) {
	ctx, span := startSpan(ctx, "gate.reject", attribute.String(attrIntervention, id.String()))
	iv, err := g.reject(ctx, id, by, note)
	endSpan(span, iv, err)
	return iv, err
}

func (g *Gate) reject(ctx context.Context, id uuid.UUID, by Principal, note string) (Intervention, error) {
	iv, err := g.decidable(ctx, id, by)
	if err != nil {
		return Intervention{}, err
	}
	note = strings.TrimSpace(note)
	if note == "" {
		return Intervention{}, ErrNoteRequired
	}
	if err := checkNote(note); err != nil {
		return Intervention{}, err
	}
	now := g.clock.Now().UTC()
	return g.store.Reject(ctx, iv.ID, by.ID, note, now)
}

// checkNote rejects a note that is too long or not valid text.
func checkNote(note string) error {
	switch {
	case utf8.RuneCountInString(note) > MaxNoteLen:
		return invalid("note is longer than %d characters", MaxNoteLen)
	case !Storable(note):
		return invalid("note is not valid text")
	}
	return nil
}
