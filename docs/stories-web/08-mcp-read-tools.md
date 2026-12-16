# 08 Read a factory's stories and ledger through MCP

**As** a person whose AI client is connected,
**I want** it to list my factories, members and stories and read any item and its ledger,
**so that** it can answer questions about the work as 1.x's MCP could.

## Acceptance criteria

1. Given list_factories, then it returns the factories the grant names and the account is bound in: slug, hub ID, applied policy and mode, the principal and roles, and counts.
2. Given list_members(factory), then it returns the applied policy's members with name, origin, host and default workflow, and marks the control repository; a member whose origin the applied policy does not record (applied before Origins existed, story 02) has origin and host empty and recorded: false.
3. Given list_items(factory, filters, cursor, limit), then it returns frame.List rows with the same filters as the web list (03) and next_cursor; a limit over 200 is refused.
4. Given get_item(factory, item_id), then it returns frame.Item, the item's events (paged by sequence) and its evidence and attachment list.
5. Given get_attachment(factory, item_id, sha256), then it returns the body of a blob that item's events cite by frame.Cited (structured fields only, SPEC 17.4.4), as text up to 1 MiB or base64 for binary; a blob the item does not cite is refused as not found, including one whose digest appears only in a free-text field of the item's events (a test); a larger body is refused naming its size.
6. Given get_ledger(factory, after, limit), then it returns events with previous hash and hash, and the head; given status(factory), then the activity frame (A.7); given list_requests(factory), then forwarded requests with screening.
7. Given a factory the grant does not name, or one the account is not bound in, then every tool refuses with a tool error naming the factory; nothing of it is returned.
8. Given a grant of scope satelle.read, then every tool here works.
9. Given get_guide, then it describes these tools in factory terms and says which 1.x tools are not offered and why (SPEC 17.4.5).
10. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`server/mcp/` (tools), `frame/` (read only; List from 03, Cited from 05).

## Out of scope

Writes (09); answering requests.
