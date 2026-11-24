package creditusage

import "errors"

// FeatureEmailReply is ai.EMAIL_REPLY. It lives here so pkg/model can exempt
// AI email replies from the user credit limit without importing pkg/ai.
const FeatureEmailReply = "email_reply"

// ErrOrgHasReachedCreditLimit is the one org-limit error value;
// ai.ErrOrgHasReachedCreditLimit and util.ErrorOrgHasReachedCreditLimit alias
// it so errors.Is works across packages.
var ErrOrgHasReachedCreditLimit = errors.New("org has reached credit limit")

// ErrUserHasReachedCreditLimit is returned when a user hits the personal
// limit an org admin set (Role.CreditLimits). It matches
// ErrOrgHasReachedCreditLimit under errors.Is, so every existing "out of
// credits" branch also stops on it, while its own message tells the user why.
var ErrUserHasReachedCreditLimit error = userLimitError{}

type userLimitError struct{}

func (userLimitError) Error() string { return "user has reached their personal credit limit" }

func (userLimitError) Is(target error) bool { return target == ErrOrgHasReachedCreditLimit }

// ErrAgentHasReachedCreditLimit is returned when an agent hits its own
// daily/weekly/absolute limit (AgentConfig.CreditLimits). Like the user error
// it matches ErrOrgHasReachedCreditLimit under errors.Is, so existing branches
// are unchanged, while its own message tells the user which limit stopped it.
var ErrAgentHasReachedCreditLimit error = agentLimitError{}

type agentLimitError struct{}

func (agentLimitError) Error() string { return "agent has reached its credit limit" }

func (agentLimitError) Is(target error) bool { return target == ErrOrgHasReachedCreditLimit }

// LimitErrorDetail is the message for whichever limit blocked the call
// (agent, user, or org), for places that show the reason to the user (e.g. a
// signal card). LimitErrorMessage stays as-is since the frontend keys its
// 402 modals off that body.
func LimitErrorDetail(err error) string {
	if errors.Is(err, ErrAgentHasReachedCreditLimit) {
		return ErrAgentHasReachedCreditLimit.Error()
	}
	return LimitErrorMessage(err)
}

// LimitErrorMessage is the 402 body for a credit-limit error: the personal
// limit message when a user limit blocked the call, else the org message.
// The frontend shows a different modal for each.
func LimitErrorMessage(err error) string {
	if errors.Is(err, ErrUserHasReachedCreditLimit) {
		return ErrUserHasReachedCreditLimit.Error()
	}
	return ErrOrgHasReachedCreditLimit.Error()
}
