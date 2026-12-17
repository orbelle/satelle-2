# Web UI, factories and MCP: stories

Delivery order for SPEC 17.4. Each story is small enough for one coding session, ships on its own and leaves the
server working. Sign-in (docs/stories-login/) comes first; these need its stories 01 to 04, and story 07 needs story 02
(refresh and revocation). Every story works on either ledger store: the single volume, or Postgres and Tigris for
the hosted satelle-dev (SPEC 22.4); many factories are story 08 of docs/stories-login/, and neither changes a route or
tool here.

The public site and the server are two binaries from this repository, deployed as two Fly apps (SPEC decision 17):
satelle-site is public and stateless, the server (satelle-dev) holds sign-in, the hub, the signed-in web UI, the
/account pages and MCP. Web and MCP actions never record a station change: they only call existing hub commands
the acting principal's grant and roles authorise, and the kernel moves items (the owner's rule, SPEC 17.4).

1. [01-public-site.md](01-public-site.md): the site binary: landing, product, docs generated from help topics; shared web/assets.
2. [01b-site-app-and-dns.md](01b-site-app-and-dns.md): infrastructure factory: the satelle-2-site Fly app, deploy on land, the staged DNS cutover.
3. [01c-server-sign-in-and-out.md](01c-server-sign-in-and-out.md): the server's signed-out page, sign-in return path, sign-out, /account/connections.
4. [02-factory-at-the-server.md](02-factory-at-the-server.md): factories replace workspaces at the server; /f, the factory home with the activity frame, members with origins kept in the applied policy.
5. [03-story-list.md](03-story-list.md): the story list with filters, one state vocabulary, a cached verified snapshot and cursor paging for thousands of stories.
6. [04-item-detail-and-ledger.md](04-item-detail-and-ledger.md): item detail; the item's and the factory's ledger with chain verification.
7. [05-attachments-and-evidence.md](05-attachments-and-evidence.md): blobs cited by structured fields, served safely; story bodies rendered.
8. [06-web-actions.md](06-web-actions.md): raise a story and answer a request (all three modes) from the web, through hub commands.
9. [07-mcp-authorization.md](07-mcp-authorization.md): MCP clients (metadata documents fetched defensively, registration), consent, grant kind mcp, grants listing and revocation.
10. [07b-mcp-transport.md](07b-mcp-transport.md): streamable HTTP at /mcp, bearer only, Origin check, step-up on insufficient scope.
11. [08-mcp-read-tools.md](08-mcp-read-tools.md): list_factories, list_members, list_items, get_item, get_attachment, get_ledger, status, list_requests.
12. [09-mcp-create-story.md](09-mcp-create-story.md): create_story reaches the factory's intake under role intake.
13. [10-import-1x-stories.md](10-import-1x-stories.md): the owner imports a 1.x project's stories into a factory once.

Later, not in these stories: park, unpark and cancel from the web (the hub commands exist; a web-only story adds
the forms); a person's note on an item (open question 3 below); the 1.x blog; intake rules from forge events
(designed in SPEC 24, docs/stories-integrations/); the
site's own factory workflow is a process item (SPEC section 13), not a story here.

No story changes the live satelle-server (version 1).

**The hosted unit is a workspace** (SPEC 24.3, decision 25): before each of 01c and 02 to 09 is raised, edit its
paths, tool names and words as 24.3 lists (/f to /w, list_factories to list_workspaces, the factory argument to
workspace, SATELLE_DEV_FACTORY to SATELLE_DEV_WORKSPACE). A workspace is one factory at the server; nothing here
becomes a grouping. Integrations and their page /w/<slug>/integrations are docs/stories-integrations/.

The cut-over from 1.x (SPEC 23, docs/stories-cutover/) orders these stories among its steps: the site and its
answers to 1.x's public paths (01, 01b and cutover 08) before the apex moves; 10's import after cutover 06 has
tried it and 1.x is frozen (cutover 10); 01b AC 3's plan runs only after the parked record (cutover 11, 13).
Open question 4 below is decided as recommended by cutover 06 (satelle story export-1x).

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
5. **Open 1.x stories on import.** Import them parked at their workflow's start, import only done and cancelled
   ones, or import them into the backlog to be worked. *Recommendation:* placed by the kernel at the start and
   parked in the same story.import, so nothing starts by itself, policy.apply leaves them alone, and a person
   unparks what is still wanted.
6. **Which 1.x workspaces become factories.** *Recommendation:* one factory per 1.x workspace the owner keeps,
   created by hand; its 1.x projects become members only if the owner adds them to the policy; other workspaces
   are not carried over.
7. **Web technology.** *Recommendation:* server-rendered HTML with Go templates and a little script, as 1.x
   satelled did, not 1.x satelle-server's script-built pages: no build step in the browser, works without
   JavaScript, easy to test in Go. The site and the server share web/assets.
8. **Park, unpark and cancel from the web.** They are already hub commands (park and unpark by any person
   principal, story.cancel by a person with role owner; hub/protocol.go, factory/park.go, factory/close.go).
   *Recommendation:* a later web-only story offers them on the item page behind a confirmation page, calling those
   commands; story.close stays CLI-only because its caller must check the commit against the member's main in a
   checkout.
