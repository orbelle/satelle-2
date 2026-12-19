    satelle flow [--json] [--window DURATION] [--since REV_OR_TIME]
                                                   the orchestrator's live flow report: open work, velocity, and
                                                   per station the items waiting and the oldest wait, median dwell
                                                   and visits over [flow] window (all time without one) and returns
                                                   to rework by the gate that caused them; for each host slot its
                                                   holder and every waiter with how long it has waited. --since
                                                   (a time such as 2026-12-17 or RFC 3339, or an applied policy
                                                   revision) shows each measure before and after that point.
                                                   Over --window (default 7d; d, h or m), from the ledger: per
                                                   station the median, p90 and total minutes of waiting and of
                                                   work (a performer station: waiting for a slot, then agent; a
                                                   gate station: waiting for the gate, then the gate's own ms; a
                                                   review station: waiting for review, then review), the done
                                                   stories' lead time and rounds, the ten longest lead times with
                                                   minutes per phase (slot_wait, agent, gate_wait, gate, review,
                                                   candidate_wait, train, wait) and rounds, and the returns to a
                                                   performer station by gate and finding id with counts; --json
                                                   gives the same figures under phases. satelle tui shows them in
                                                   its Flow view (Tab), over the last 7d
