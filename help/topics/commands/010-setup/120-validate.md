    satelle validate [--rev REV] [--plan | --json] check policy files (working tree, or a commit) and print posture;
                                                   --json prints the diagnostics as JSON (exit 2 on an error);
                                                   --plan also previews each item migration policy apply would make
                                                   (would migrate ITEM WORKFLOW/OLD -> NEW), or the error that would
                                                   refuse the apply, against the ledger's items in flight, and the
                                                   driver's post-apply reconciliation of items at a judge, approval
                                                   or land station: would route back ITEM WORKFLOW/STATION -> TARGET: REASON
                                                   and would re-present ITEM WORKFLOW/STATION REV (satelle help workflows)
