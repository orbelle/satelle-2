# 02 Forge identities on the serve host, never anywhere else

## Description

As the factory's owner, I want each forge identity named in the serve host's serve.local.toml with its key in a
private file, tokens minted from it per call, and no value reaching the ledger, a log, a session or a check, so that
forge-pr landing holds its credentials only where the driver runs.

SPEC 25.7.

## Acceptance criteria

1. Given [forge.identities.NAME] in serve.local.toml with provider, use (land or review) and its key or token file, when serve starts, then the identity is loaded; given a file readable by another OS user, a missing file, an unknown provider or use, then serve refuses to start, naming the identity and never the value.
2. Given a GitHub land identity, when a call needs a token, then an installation token is minted for that one repository and revoked after the call; given an Azure DevOps identity, then an Entra access token is minted from the certificate and held in memory only for its lifetime.
3. Given an identity declared use review, when the driver asks for it as a land identity (or the reverse), then the request is refused.
4. Given marker values for every key and token and fake forges that issue marker tokens, when open, state, vote and complete run, then no marker appears in the chain, any blob, the captured log, an error, any agent session's environment or files, or any check gate's environment.
5. Given the implementation in satelle-2, when go test -race -count=1 ./... and go vet ./... run, then both pass.

## Depends on

01.

## Out of scope

Calling a real forge. Rotation tooling.
