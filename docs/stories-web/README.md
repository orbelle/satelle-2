# Web UI, factories and MCP: stories

Delivery order for SPEC 17.4. Each story is small enough for one coding session, ships on its own and leaves the
server working. Sign-in (docs/stories-login/) comes first; these need its stories 01 to 04, and story 07 needs story 02
(refresh and revocation). Every story works on today's single-volume store; Postgres is story 08 of
docs/stories-login/ and changes no route or tool here.

1. [01-landing-redesign.md](01-landing-redesign.md): the public pages: landing, product, docs entry, sign in.
2. [02-factory-at-the-server.md](02-factory-at-the-server.md): factories replace workspaces at the server; /f, the factory home with the activity frame, members.
3. [03-story-list.md](03-story-list.md): the story list with filters and cursor paging for thousands of stories.
4. [04-item-detail-and-ledger.md](04-item-detail-and-ledger.md): item detail; the item's and the factory's ledger with chain verification.
5. [05-attachments-and-evidence.md](05-attachments-and-evidence.md): cited blobs served safely; story bodies rendered.
6. [06-web-actions.md](06-web-actions.md): raise a story and answer a request from the web, through hub commands.
7. [07-mcp-connection.md](07-mcp-connection.md): MCP transport and authorization through the server's own OAuth server.
8. [08-mcp-read-tools.md](08-mcp-read-tools.md): list_factories, list_members, list_items, get_item, get_attachment, get_ledger, status, list_requests.
9. [09-mcp-create-story.md](09-mcp-create-story.md): create_story reaches the factory's intake under role intake.
10. [10-import-1x-stories.md](10-import-1x-stories.md): the owner imports a 1.x project's stories into a factory once.

Later, not in these stories: park, unpark and cancel from the web (each needs a hub command first); a person's note
on an item (open question 3 below); the 1.x blog; intake rules from forge events.

No story changes the live satelle-server (version 1).

## Open questions for the owner

Each has a recommendation; the design above follows the recommendation until the owner decides otherwise.

1. **One MCP endpoint or one per factory?** One `<base>/mcp` whose grant names the factories the person ticks at
   consent, or `<base>/f/<factory>/mcp` with one grant each (as the CLI has). *Recommendation:* one endpoint. An AI
   client is set up once, and the consent list keeps the reach narrow.
2. **Answer requests through MCP?** 1.x offered answer_request. An answer is a person's word (SPEC 15.4), and a
   call from an AI client under a person's grant does not show that a person chose. *Recommendation:* not in MCP;
   answer in the web UI, tui or CLI. Revisit with a per-call confirmation if MCP clients gain one.
3. **A person's note on an item** (1.x attach, and the useful part of update_item). No Satelle 2 verb lets a person
   attach a note. *Recommendation:* a later story adds `satelle note ITEM --file F` (hub command note.add: a blob
   and an event, shown on the item page, never gate input), then the web form and an MCP attach tool.
4. **How the 1.x export is made.** *Recommendation:* a read-only exporter in this repository that calls 1.x's MCP
   read tools (list_items, get_item, get_attachment) under the owner's 1.x sign-in and writes the JSON Lines file;
   satelle-server does not change. The alternative, an export command in satelle-server, changes 1.x.
5. **Open 1.x stories on import.** Import them unplaced and parked, import only done and cancelled ones, or import
   them into the backlog to be worked. *Recommendation:* unplaced and parked, so nothing starts by itself and a
   person unparks what is still wanted.
6. **Which 1.x workspaces become factories.** *Recommendation:* one factory per 1.x workspace the owner keeps,
   created by hand; its 1.x projects become members only if the owner adds them to the policy; other workspaces
   are not carried over.
7. **Web technology.** *Recommendation:* server-rendered HTML with Go templates and a little script, as 1.x
   satelled did, not 1.x satelle-server's script-built pages: no build step, works without JavaScript, easy to test
   in Go.
8. **Park, unpark and cancel from the web.** They are CLI verbs but not hub commands, so a hosted factory's web
   cannot offer them yet. *Recommendation:* a follow-up story makes them hub commands (park and unpark by a person
   with role operator, cancel by the owner), then the item page offers them.
