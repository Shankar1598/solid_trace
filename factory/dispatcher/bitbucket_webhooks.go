package dispatcher

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/forge"
)

// Bitbucket's webhooks have no time, so the signature is the only check,
// and the request UUID is the delivery id.

const (
	bitbucketSignatureHeader = "X-Hub-Signature"
	bitbucketEventHeader     = "X-Event-Key"
	bitbucketDeliveryHeader  = "X-Request-UUID"
)

const (
	bitbucketPRFulfilled = "pullrequest:fulfilled"
	bitbucketPRRejected  = "pullrequest:rejected"
	bitbucketPRComment   = "pullrequest:comment_created"
)

type bitbucketWebhooks struct{ d *Dispatcher }

func (bitbucketWebhooks) Kind() string { return dispatcherapi.ForgeBitbucket }

func (bitbucketWebhooks) Signature(header http.Header, body []byte) ([]byte, []byte, error) {
	value, ok := strings.CutPrefix(header.Get(bitbucketSignatureHeader), "sha256=")
	if !ok {
		return nil, nil, errors.New("the webhook has no " + bitbucketSignatureHeader + " of the form sha256=<hex>")
	}
	signature, err := hex.DecodeString(value)
	return body, signature, err
}

func (k bitbucketWebhooks) Delivery(header http.Header, body []byte, _ time.Time) (Delivery, error) {
	delivery := Delivery{ID: header.Get(bitbucketDeliveryHeader)}
	event := header.Get(bitbucketEventHeader)
	switch event {
	case bitbucketPRFulfilled, bitbucketPRRejected, bitbucketPRComment:
	default:
		delivery.Ignored = true
		return delivery, nil
	}
	var payload struct {
		PullRequest struct {
			ID int `json:"id"`
		} `json:"pullrequest"`
		Repository struct {
			FullName  string `json:"full_name"`
			IsPrivate *bool  `json:"is_private"`
		} `json:"repository"`
		Comment struct {
			Content struct {
				Raw string `json:"raw"`
			} `json:"content"`
		} `json:"comment"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Delivery{}, err
	}
	workspace, slug, ok := strings.Cut(payload.Repository.FullName, "/")
	if payload.PullRequest.ID <= 0 || !ok || workspace == "" || slug == "" || strings.Contains(slug, "/") {
		return Delivery{}, errors.New("the event has no pullrequest.id and repository.full_name")
	}
	delivery.Entity = prEntity(payload.Repository.FullName, payload.PullRequest.ID)
	if event == bitbucketPRComment {
		if !triggers(payload.Comment.Content.Raw, k.d.config.triggerWord()) {
			return Delivery{ID: delivery.ID, Ignored: true}, nil
		}
		if p := payload.Repository.IsPrivate; p != nil && !*p {
			delivery.Entity = publicPrefix + delivery.Entity
		}
		delivery.Entity = commentsEntityPrefix + delivery.Entity
	}
	return delivery, nil
}

func prEntity(fullName string, id int) string {
	return strings.ToLower(fullName) + "#" + strconv.Itoa(id)
}

func splitPREntity(entity string) (string, int, error) {
	fullName, number, ok := strings.Cut(entity, "#")
	id, err := strconv.Atoi(number)
	if !ok || err != nil || id <= 0 {
		return "", 0, fmt.Errorf("the entity %q is not a PR", entity)
	}
	return fullName, id, nil
}

func (bitbucketWebhooks) Backstop(WebhookSource) time.Duration { return prCheckEvery }

func (k bitbucketWebhooks) Reconcile(ctx context.Context, source WebhookSource, entity string) ([]string, error) {
	if entity == "" {
		k.retryComments(ctx, source)
		return nil, nil
	}
	if pr, ok := strings.CutPrefix(entity, commentsEntityPrefix); ok {
		return k.commentsStep(ctx, source, pr)
	}
	fullName, id, err := splitPREntity(entity)
	if err != nil {
		return nil, err
	}
	d := k.d
	runs, err := d.store.closingRuns(`organization_id = ? AND closed_at IS NULL AND pr_id = ? AND pr_outcome = ''`,
		source.organizationID, id)
	if err != nil {
		return nil, err
	}
	var changed []string
	var errs []error
	for _, r := range runs {
		f, repository, err := d.runForge(r)
		if err != nil {
			errs = append(errs, fmt.Errorf("the Run %s: %w", r.id, err))
			continue
		}
		if !strings.EqualFold(repository, forge.BitbucketHost+"/"+fullName) {
			continue
		}
		outcome, err := prOutcomeOn(ctx, f, repository, id)
		if err != nil {
			errs = append(errs, fmt.Errorf("the Run %s: %w", r.id, err))
			continue
		}
		if outcome == "" {
			continue
		}
		now := d.now()
		if err := d.store.savePROutcome(r.id, outcome, now); err != nil {
			errs = append(errs, fmt.Errorf("the Run %s: %w", r.id, err))
			continue
		}
		d.log.Info("a Bitbucket webhook gave the outcome of a Run's PR", "run", r.id, "outcome", outcome)
		reason := closePRDeclined
		if outcome == dispatcherapi.PRMerged {
			reason = closePRMerged
		}
		d.close(ctx, r, reason, now)
		changed = append(changed, entity)
	}
	return changed, errors.Join(errs...)
}
