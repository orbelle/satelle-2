#!/bin/sh
set -eu

if [ $# -ne 0 ]; then
	echo "usage: scripts/cost-gate.sh" >&2
	exit 2
fi

quota=6.25%
cpu_max="6250 100000"
cd "$(dirname "$0")/.."
root=$(pwd)
bin=$(mktemp -d)
trap 'rm -rf "$bin"' EXIT

go test -c -o "$bin/server.test" ./server
go test -c -o "$bin/ledgerpg.test" ./server/ledgerpg
go test -c -tags perf -o "$bin/ledgerpg-perf.test" ./server/ledgerpg
go test -c -tags perf -o "$bin/factory-perf.test" ./factory

systemd-run --user --scope --quiet -p CPUQuota=$quota -- env PATH="$PATH" HOME="$HOME" ${SATELLE_TEST_POSTGRES_URL:+SATELLE_TEST_POSTGRES_URL="$SATELLE_TEST_POSTGRES_URL"} \
	COST_BIN="$bin" COST_ROOT="$root" COST_CPU_MAX="$cpu_max" sh -eu -c '
max=$(cat "/sys/fs/cgroup$(cut -d: -f3 /proc/self/cgroup)/cpu.max")
if [ "$max" != "$COST_CPU_MAX" ]; then
	echo "cost-gate: the tests run under cpu.max \"$max\", not \"$COST_CPU_MAX\" (6.25% of one core)" >&2
	exit 1
fi
echo "cost-gate: cpu.max $max"
failed=
cd "$COST_ROOT/server"
"$COST_BIN/server.test" -test.count=1 -test.timeout=20m -test.v -test.run "^(TestAC1EveryHubRouteAndCommandOpStaysWithinItsPostgresBudget|TestAC4TheBudgetFailsWithTwoPointTwoPointOneNinetyFoursPerRequestExpiryRead)\$" || failed="$failed server"
cd "$COST_ROOT/server/ledgerpg"
"$COST_BIN/ledgerpg.test" -test.count=1 -test.timeout=20m -test.v -test.run "^(TestAC2TheSameCommandsWriteTheSameBytesAt500And20000Items|TestAC4UnderOverloadNoCommandCommitsForAGoneClientAndTheHubRecovers)\$" || failed="$failed server/ledgerpg"
"$COST_BIN/ledgerpg-perf.test" -test.count=1 -test.timeout=20m -test.v -test.run "^(TestAC2TheSameCommandsCostTheSameCPUAt500And20000Items|TestAC2TheSameCommandsWriteTheSameWALAt500And20000Items|TestAC4ACommitOnTheFactoryProfileLedgerCostsAtMostFiveMillisecondsOfCPU)\$" || failed="$failed server/ledgerpg(perf)"
cd "$COST_ROOT/factory"
"$COST_BIN/factory-perf.test" -test.count=1 -test.timeout=20m -test.v -test.run "^(TestAC1TheSealOfAOneItemCommitCostsTheSameCPUAt800And20000Items)\$" || failed="$failed factory(perf)"
if [ -n "$failed" ]; then
	echo "cost-gate: the cost tests failed under cpu.max $max (6.25% of one core) in:$failed"
	exit 1
fi
echo "cost-gate: the cost tests passed under cpu.max $max (6.25% of one core)"
'
