    satelle orchestrate [--harness NAME] [-- ARGS] start the factory's orchestrator in the control checkout:
                                                   claude --settings runtime/harness/REV/claude-orchestrator.json
                                                   --permission-mode auto ARGS, with SATELLE_ROLE and
                                                   SATELLE_PRINCIPAL=orchestrator (install already puts both, and
                                                   the allow list, in .claude/settings.local.json, so a session
                                                   started there, as in herdr, needs no orchestrate);
                                                   NAME defaults to [orchestrator] harness, else claude when
                                                   required; refuses a harness outside the required set, a
                                                   missing CLI or stale settings (run satelle install)
