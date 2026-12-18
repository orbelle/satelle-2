package hub

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
)

const (
	InfoPath            = "/v1/hub"
	ReplaceBlankPath    = "/v1/seed/replace-blank/"
	ReplaceUnseededPath = "/v1/seed/replace-unseeded/"
	ArchivedPrefix      = "archived-"
	OpHubRetire         = "hub.retire"
)

const (
	StoreVolume   = "volume"
	StorePostgres = "postgres"
	StoreTigris   = "tigris"
)

const (
	HubAwaitingOwner = "awaiting-owner"
	HubBlank         = "blank"
	HubWork          = "work"
	HubUnseeded      = "unseeded work"
	HubRetired       = "retired"
)

const (
	FeatureSeed             = "seed"
	FeatureDeviceLogin      = "device-login"
	FeatureLeaseCredentials = "lease-credentials"
	FeatureReplaceBlank     = "replace-blank"
	FeatureReplaceUnseeded  = "replace-unseeded"
	FeatureRetire           = "hub-retire"
)

var ErrNotBoundOwner = errors.New("only the hub's bound owner may seed over its ledger")

var Commands = []string{"principal.add", "token.add", "token.rm", "token.ls", "story.new", factory.OpStoryRevise, "story.done",
	factory.OpStoryClose, factory.OpStoryCancel, factory.OpClaim, factory.OpRenew, factory.OpRelease, "lease.check",
	factory.OpWorktree, factory.OpBind, "renew.bound", factory.OpPush, factory.OpPushed, "push.diverged",
	factory.OpPresent, factory.OpClassify, "advisory.accept", "observe", factory.OpLaunch, factory.OpRunState,
	"lease.orphan", "replica.diverged", "request.ask", "request.answer", factory.OpRequestAct, factory.OpRequestActed, "fault.record", "item.land",
	factory.OpApplyCancel, factory.OpPark, factory.OpUnpark, factory.OpTrainAbandon, factory.OpReturn, factory.OpResume, factory.OpTrainOpen, factory.OpTrainClaim,
	factory.OpTrainStep, factory.OpTrainCleaned, factory.OpContainment, factory.OpDriverUpgraded, factory.OpDriverRolledBack, OpUpgradeOverdue, OpHubRetire,
	"policy.apply", factory.OpStoryImport, factory.OpStoryTag, factory.OpStoryConfirm, factory.OpDriverClaim, factory.OpDriverRenew, factory.OpDriverRelease, factory.OpDriverReport, factory.OpPrioritySet, factory.OpPriorityClear}

var DriverCommands = append([]string{factory.OpDriverClaim, factory.OpDriverRenew, factory.OpDriverRelease, factory.OpDriverReport}, DriverOps...)

func Accepted() []string {
	out := slices.Clone(Commands)
	for _, op := range DriverCommands {
		if !slices.Contains(out, op) {
			out = append(out, op)
		}
	}
	return out
}

type HubInfo struct {
	Commands   []string          `json:"commands"`
	Features   []string          `json:"features,omitempty"`
	Ledger     string            `json:"ledger"`
	Blobs      string            `json:"blobs"`
	State      string            `json:"state"`
	Detail     string            `json:"detail,omitempty"`
	Owner      string            `json:"owner,omitempty"`
	Credential string            `json:"credential,omitempty"`
	Grant      *SeedGrant        `json:"grant,omitempty"`
	Unseeded   *factory.Unseeded `json:"unseeded,omitempty"`
}

type Storage struct {
	Ledger, Blobs string
}

type BlankSeed struct {
	Owner      func() (string, error)
	TokenFiles bool
	Volume     string
	Publish    func(archived *factory.State, kept []string, seeded string) error
	Archive    func(archived *factory.State) string
}

func ArchiveName(archived *factory.State) string {
	return fmt.Sprintf("%s%s-%d", ArchivedPrefix, archived.HubID, archived.Sequence)
}

func (h Server) info(s *factory.State, owner string) *HubInfo {
	in := &HubInfo{Commands: Accepted(), Features: slices.Clone(h.Features),
		Ledger: StoreVolume, Blobs: StoreVolume, State: HubAwaitingOwner, Owner: owner}
	if h.Storage.Ledger != "" {
		in.Ledger = h.Storage.Ledger
	}
	if h.Storage.Blobs != "" {
		in.Blobs = h.Storage.Blobs
	}
	in.Features = append(in.Features, FeatureRetire)
	if h.Blank != nil {
		in.Features = append(in.Features, FeatureReplaceBlank, FeatureReplaceUnseeded)
	}
	if s == nil {
		return in
	}
	if r, ok := factory.HostedRetired(s); ok {
		in.State, in.Detail = HubRetired, "went back to host "+r.Host
		return in
	}
	in.State = HubBlank
	if err := h.Factory.NeverSeeded(); err != nil {
		in.State, in.Detail = HubWork, err.Error()
	} else if err := factory.InitOnly(s); err != nil {
		in.State, in.Detail = HubWork, err.Error()
		if u, uerr := h.Factory.Unseeded(s); uerr == nil {
			in.State, in.Detail, in.Unseeded = HubUnseeded, u.Summary(), &u
		} else {
			in.Detail += "; not unseeded work: " + uerr.Error()
		}
	} else if held, err := h.Factory.HoldsBlobs(); err != nil {
		in.State, in.Detail = HubWork, "cannot tell whether the hub holds blobs: "+err.Error()
	} else if held {
		in.State, in.Detail = HubWork, factory.ErrBlankHoldsBlobs.Error()
	}
	return in
}

func (h Server) boundOwner() string {
	if h.Blank == nil || h.Blank.Owner == nil {
		return ""
	}
	owner, _ := h.Blank.Owner()
	return owner
}

func (h Server) replaceBlank(w http.ResponseWriter, r *http.Request, actor, credential string, grant *SeedGrant, rep *Reply) (int, string) {
	return h.replaceArchived(w, r, actor, credential, grant, rep, ReplaceBlankPath, func(swap func(*factory.State, []string) error) error {
		return h.Factory.ReplaceBlank(func(blank *factory.State) error { return swap(blank, nil) })
	})
}

func (h Server) replaceUnseeded(w http.ResponseWriter, r *http.Request, actor, credential string, grant *SeedGrant, rep *Reply) (int, string) {
	return h.replaceArchived(w, r, actor, credential, grant, rep, ReplaceUnseededPath, func(swap func(*factory.State, []string) error) error {
		return h.Factory.ReplaceUnseeded(func(unseeded *factory.State, work factory.Unseeded) error {
			return swap(unseeded, work.Blobs)
		})
	})
}

func (h Server) replaceArchived(w http.ResponseWriter, r *http.Request, actor, credential string, grant *SeedGrant, rep *Reply, prefix string,
	replace func(swap func(archived *factory.State, kept []string) error) error) (int, string) {
	if h.Blank == nil || h.Blank.Owner == nil || h.Blank.Publish == nil {
		return http.StatusNotFound, "this hub does not accept a seed over its ledger"
	}
	if !grant.SeedsAsOwner(credential) {
		return http.StatusForbidden, SeedCredentialRefusal(ErrNotBoundOwner, credential, grant)
	}
	owner, err := h.Blank.Owner()
	if err != nil {
		return http.StatusServiceUnavailable, "cannot read the bound owner"
	}
	if owner == "" || actor != owner {
		return http.StatusForbidden, ErrNotBoundOwner.Error()
	}
	sum := strings.TrimPrefix(r.URL.Path, prefix)
	if !factory.ValidBlobDigest(sum) {
		return http.StatusNotFound, "expected a seed archive"
	}
	var pos Position
	err = replace(func(archived *factory.State, kept []string) error {
		tmp, err := os.MkdirTemp(h.Blank.Volume, ".incoming-seed-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		state, err := unpackSeed(tmp, sum, http.MaxBytesReader(w, r.Body, maxSeed), seedRules{Owner: owner, TokenFiles: h.Blank.TokenFiles})
		if err != nil {
			return err
		}
		if state.HubID == archived.HubID {
			return errors.New("the seed carries the archived ledger's own hub ID")
		}
		if err := os.WriteFile(filepath.Join(tmp, "lock"), nil, 0600); err != nil {
			return err
		}
		at := At(archived)
		seeded := &factory.Factory{Dir: tmp}
		record := factory.Seeded{Hub: at.Hub, Seq: at.Head.Seq, Hash: at.Head.Hash, Stories: archivedStories(archived), Principal: actor, GrantKind: credential}
		if grant != nil {
			record.Host = grant.Host
		}
		if h.Blank.Archive != nil {
			record.Archive = h.Blank.Archive(archived)
		}
		if err := seeded.RecordSeeded(actor, record); err != nil {
			return err
		}
		after, err := seeded.Snapshot()
		if err != nil {
			return err
		}
		if err := h.Blank.Publish(archived, kept, tmp); err != nil {
			return err
		}
		pos = At(after)
		return nil
	})
	if err != nil {
		return http.StatusConflict, err.Error()
	}
	rep.Position = pos
	return http.StatusOK, ""
}

func archivedStories(s *factory.State) []string {
	var ids []string
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		if s.Items[id].Kind == factory.StoryKind {
			ids = append(ids, id)
		}
	}
	return ids
}

func VolumePublish(data string) func(blank *factory.State, kept []string, seeded string) error {
	return func(blank *factory.State, _ []string, seeded string) error {
		authority := filepath.Join(data, "authority")
		aside := filepath.Join(data, ArchiveName(blank))
		if err := os.Rename(authority, aside); err != nil {
			return err
		}
		if err := publish(data, seeded); err != nil {
			return errors.Join(err, os.Rename(aside, authority))
		}
		return nil
	}
}
