package ipc

import (
	"context"
	"errors"
	"regexp"

	"splitway/internal/profile"
	"splitway/internal/subscription"
)

var (
	shareID       = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	shareRevision = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// ShareTarget identifies a subscription or one of its members. Secret refs
// and executable paths are never accepted from the client.
type ShareTarget struct {
	SubscriptionID string `json:"subscriptionId"`
	ProfileID      string `json:"profileId,omitempty"`
}

func (p ShareTarget) Validate() error {
	if !shareID.MatchString(p.SubscriptionID) || (p.ProfileID != "" && !shareID.MatchString(p.ProfileID)) {
		return errors.New("invalid sharing target")
	}
	return nil
}

type ShareExportParams struct {
	ShareTarget
	Revision string `json:"revision"`
}

func (p ShareExportParams) Validate() error {
	if !shareRevision.MatchString(p.Revision) {
		return errors.New("a confirmed revision is required")
	}
	return p.ShareTarget.Validate()
}

type ShareResult struct {
	URI string `json:"uri"`
}

func requireMachineExport(who Identity) error {
	if who.SID == "" || !who.Administrator {
		return Errorf(CodeInsufficientRights, "Only a Windows administrator with an elevated token can export machine keys.")
	}
	return nil
}

func requireShareHelper(ctx context.Context) error {
	who := caller(ctx)
	if err := requireMachineExport(who); err != nil {
		return err
	}
	if !who.InstalledUI {
		return Errorf(CodeInsufficientRights, "Use the installed SplitWay helper.")
	}
	return nil
}

// RegisterShare binds each operation to the named-pipe identity. An empty
// revision requests metadata only. Export compares it under the store lock.
func RegisterShare(r *Router, share func(string, string, string) (subscription.ShareInfo, string, error)) {
	// The installed GUI may request just the public name and a snapshot digest
	// before UAC. An empty approved revision never opens the credential store.
	Register(r, "share.describe", func(ctx context.Context, p ShareTarget) (subscription.ShareInfo, error) {
		who := caller(ctx)
		if who.SID == "" || !who.InstalledUI {
			return subscription.ShareInfo{}, Errorf(CodeInsufficientRights, "Use the installed SplitWay client.")
		}
		info, _, err := share(p.SubscriptionID, p.ProfileID, "")
		return info, shareError(err)
	})
	Register(r, "share.preview", func(ctx context.Context, p ShareTarget) (subscription.ShareInfo, error) {
		if err := requireShareHelper(ctx); err != nil {
			return subscription.ShareInfo{}, err
		}
		info, _, err := share(p.SubscriptionID, p.ProfileID, "")
		return info, shareError(err)
	})
	Register(r, "share.export", func(ctx context.Context, p ShareExportParams) (ShareResult, error) {
		if err := requireShareHelper(ctx); err != nil {
			return ShareResult{}, err
		}
		_, uri, err := share(p.SubscriptionID, p.ProfileID, p.Revision)
		return ShareResult{URI: uri}, shareError(err)
	})
}

func shareError(err error) error {
	if errors.Is(err, profile.ErrUnshareable) {
		return Errorf(CodeProfileInvalid, "This configuration cannot be represented as a link.")
	}
	if errors.Is(err, subscription.ErrNotFound) {
		return Errorf(CodeNotFound, "The sharing target changed or is no longer available.")
	}
	if err != nil {
		return Errorf(CodeInternal, "Could not read the selected configuration.")
	}
	return nil
}
