# 11 macOS hosts take work once the Linux proof and the LaunchAgent exist

## Description

As a factory owner with a Mac, I want a macOS host to register, pass its doctor with the LaunchAgent as its service
check and take work once the factory lists darwin in [hosts] platforms, so that macOS joins after Linux is proven,
with the same registration and the same rules.

SPEC 22.6 decision 11. After 10's proof; needs service-05 and s17.

## Acceptance criteria

1. Given macOS with service-05's LaunchAgent installed, when `satelle factory doctor --json` runs, then the check service reports the agent's state and passes when it is loaded and running, and says that macOS has no watchdog.
2. Given an applied policy whose [hosts] platforms lists darwin, when a macOS host passing doctor registers, then it is available and may bind and claim stories like a Linux host.
3. Given an applied policy whose [hosts] platforms does not list darwin, when the macOS host claims, then the hub refuses it as in 10 AC 3.
4. Given darwin CI (s17), when the suite runs on darwin, then the registration and doctor tests of 01 and 02 pass there.
5. Given the implementation in satelle-2, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

10 (the Linux proof recorded), service-05 (macOS LaunchAgent), s17-platforms-macos-windows-ci.

## Out of scope

Windows (a design story after s17: the driver does not build for Windows today). Adding darwin to this factory's
[hosts] platforms (a process item).
