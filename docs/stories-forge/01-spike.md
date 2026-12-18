# 01 A spike on a scratch repository of each forge records what SPEC 25 relies on

## Description

As the factory's owner, I want each forge call and setting SPEC 25 relies on tried against a scratch repository on
GitHub and one on Azure DevOps, and the result recorded with the commands that reproduce it, so that the stories that
build forge-pr landing start from what the forges do rather than from what their documentation says.

SPEC 25.2 to 25.7 and 25.10 questions 2 and 3.

## Acceptance criteria

1. Given a scratch repository on each forge whose main requires a pull request, one approval by a person, a named status check (a build validation on Azure DevOps) and votes voided on push, when the spike runs, then docs/FORGE-SPIKE.md records for each forge the exact requests and responses (credentials and emails removed) for: opening a draft, publishing it, finding it by head, reading head, checks, votes, policy evaluation and mergeability, casting an approve and a reject vote as a review identity, and completing with a merge commit.
2. Given the same repositories, when the spike runs, then the record says, per forge, whether a review identity's approval counts toward the required approvals, whether it satisfies a policy that requires a person, whether build validation runs on a draft, and whether a vote survives a new push.
3. Given a land identity that may bypass and one that may not, when each tries to complete a pull request whose policies fail, then the record shows which completed, and what CanBypass (GitHub viewerCanMergeAsAdmin; Azure DevOps PolicyExempt and PullRequestBypassPolicy) read for each.
4. Given an invalid credential, a revoked one, an unknown repository and a rate-limited call, when each is tried, then the record gives the status and body shape each forge returns (including Azure DevOps' 203 sign-in page) and the class SPEC 25.3 assigns it.
5. Given a completed merge, when main is fetched, then the record shows the merge commit's parents and that its tree equals a local git merge --no-ff of the same head onto the same base; and given main moved after the pull request was up to date, whether each forge refuses the completion under its up-to-date setting.
6. Given a story-branch push credential, when it pushes to the protected main, then the record shows the forge refuses it.
7. Given a finding that contradicts SPEC 25, when the spike ends, then the same change corrects SPEC 25 and names the finding.

## Depends on

None.

## Out of scope

Any code in satelle-2 beyond the spike's own script under scripts/forge-spike/. GitLab and Bitbucket.
