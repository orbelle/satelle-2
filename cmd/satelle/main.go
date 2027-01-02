package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2"
	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/docs"
	"github.com/orbelle/satelle/v2/host"
)

var usage = `satelle COMMAND

Read first what a factory is made of and how it works, on one short page: satelle help factory
Then satelle help start prints the page that leads an agent from nothing to the first finished story of a factory.

  satelle without a command shows this factory on one screen, in a terminal; q ends it

  init [--from SOURCE [--folder FOLDER] [--revision REVISION]]
                                    make this git repository a factory; --from starts it with the committed
                                    .satelle folder of another one, a folder or a git address;
                                    --folder names the folder of the source in which that .satelle stands;
                                    it also does "install hooks", and makes the factory where a file of hooks
                                    has to be left as it is
  check [DIR]                       check the .satelle folder of DIR, and change nothing;
                                    in a factory or the worktree of a story it also names each open item that would
                                    lose an agent or repository it still needs;
                                    where can_run gives roles, each workflow has to be in a role;
                                    the role lead hands out the work, and orchestrator is still read for it;
                                    a role can also list a gate, which has to be there;
                                    can_run.about gives a listed role one line on what it is for, which satelle role says;
                                    a workflow that a machine leaves to others has to be there and needs a time;
                                    pool names the command that starts, stops and replaces machines, the secret it
                                    needs and how long a machine may be idle
  newer [--revision REVISION] [FILE]
                                    list what changed in the source of this factory since the commit that
                                    satelle.toml names, and whether each file was changed here too; with FILE print
                                    the change of that file for git apply; it changes nothing
  apply                             apply the committed .satelle folder; where the factory names a workflow for that,
                                    only a step of a story in it does, and applies what the story landed
  apply --first REASON              for a person at a terminal: the first apply of such a factory
  apply --repair REASON [--story ID]
                                    for a person at a terminal: apply without a story, because that workflow cannot
                                    run; ID is its story that stands still
  story new FILE [--commit COMMIT] [--for NUMBER]
                                    raise a story from a TOML file; --commit makes it a trial of that commit of the
                                    factory, which need not be applied, and changes nothing for other stories
  story revise ID FILE [--for NUMBER]
                                    replace what a story says with a TOML file
  story tag ID... [--add TAG]... [--remove TAG]... [REASON] [--for NUMBER]
                                    give tags to stories and take tags away, open or ended, and nothing else of them
                                    changes; a tag that the when of a step or a gate names is given only to an open
                                    story, needs REASON, and is not taken away this way; any other tag that the
                                    applied files act on is refused
  story contributor ID add|remove NAME [--for NUMBER]
                                    let a person of the factory contribute to a story, or no longer; it prints who
                                    contributes now. Whoever raised it always does
  request [--process] [--title TITLE] [--source SOURCE] [--link LINK] [TEXT]
                                    ask for something in plain words, given as one argument or on standard input; it
                                    prints the ID and the address of the page. Without --title the first line is the
                                    title; SOURCE and LINK say where it came from, and the same two are raised once;
                                    --process marks it as one about the process: it starts nothing, and waits for
                                    somebody with the right manage
  request --repository NAME --branch BRANCH --commit COMMIT [--fork ADDRESS] [TEXT]
                                    the same, with a commit that you wrote, which its story starts from; it takes the
                                    options above too
  hand-in REQUEST --repository NAME --branch BRANCH --commit COMMIT [--fork ADDRESS]
                                    hand in a commit for a request that is there, or a later one in place of the one
                                    before, while its story has not passed the step that works on it
  process ls                        list the open requests about the process that you may see
  process take ID... [--title TITLE] [--text TEXT] [--reason REASON]
                                    with the right manage: raise one story of the workflow that applies the factory
                                    folder from those requests, which end; whoever asked reads REASON
  process decline ID REASON         with the right manage: end such a request, with a reason that whoever asked reads
  story ls [--commit COMMIT]        list the stories and tasks; --commit lists the trials of that commit and
                                    their results
  story show ID                     show one of them
                                    a machine that does not hold the whole ledger asks the server for this, and so do
                                    story ls, status and log
  move ID STEP [--at STEP] [--adopt] [--for NUMBER] [REASON]
                                    take a route; --at names the step to go on at,
                                    --adopt goes on at STEP under the applied workflow
  hold ID [--after STORY | --until TIME] [--for NUMBER] REASON
                                    put a story on hold where it is; it goes on by itself when STORY has ended or at
                                    TIME, such as 2026-12-24T15:00, and else when it is taken off
  unhold ID [--for NUMBER] [REASON]
                                    take a story off hold; it goes on at the same step
  order ID... [--for NUMBER]        put open stories in an order, at whatever step they are: the next free place goes
                                    to the first of them that is ready and that the machine may take, before all other
                                    work, urgent work too, and so does room at the step where stories wait; what runs is
                                    not stopped; a story keeps its place until it ends or a new order takes the place of
                                    this one
  answer ID GATE yes|no REASON      answer what a person is asked; the orchestrator may too where the gate says so
  ask ITEM FILE [--for NUMBER]      ask the operator for the action in a TOML file, for an open item that has none; it
                                    prints the ID of the action, and the item waits at its step; the key only
                                    in the file proposes what only the operator has for it; with the number of a
                                    blocker or limit in place of ITEM it asks about that, with a do or a decide, and
                                    prints the same number
  raise blocker|limit [--story ID] [--same ACTION] [--mends WHAT] [--for NUMBER] [WRONG]
                                    for an agent at its work, the orchestrator or a person of the factory: raise what
                                    holds work back, and go on; WRONG says what is wrong, as one argument or on
                                    standard input, and its first line is the title; WHAT is one line on what would
                                    mend it; ACTION is the open blocker or limit with the same cause, which it then
                                    joins; an agent raises it about its own story, and the others name one with
                                    --story, or none for the factory; it prints the ID of the action
  finding new found|unchecked TEXT  for the agent of a gate that has satelle: write one thing that it found, or that it
                                    could not check, to the item that it judges; it prints the number of the entry
  finding settle NUMBER TEXT        for the orchestrator, or a person who may change the story: answer such an entry of
                                    what could not be checked, by its number, once somebody has looked it up; it
                                    works also when the item has ended
  begin [WHAT]                      for the orchestrator, in a factory where the agent of a step may act as it: say that
                                    you have begun on WHAT, an item or the number of an action or message, or a queue,
                                    so that nobody else acts on it; without WHAT, list what waits for the orchestrator,
                                    since when, who has begun on it, and why you may not
  leave WHAT                        for the orchestrator: say that you have ended with it
  reply ACTION done|cannot|NUMBER|none|once|always|yes|no|back [NOTE]
                                    for the operator: answer an open action, by its ID; done and cannot are for a do,
                                    NUMBER is the option of a decide, none refuses them all, and back asks a question;
                                    once, always and no are for an allow, which only a person answers: once and always
                                    permit the act for one run of the step, and always is kept as a wish for a rule;
                                    where actions are for the orchestrator first, it answers too, with its reason in
                                    NOTE, until the action is marked only you;
                                    yes and no are for the question of a gate, with the reason in NOTE, and only the
                                    person that the gate names gives them, as with answer, and the orchestrator
                                    where the gate says so;
                                    a blocker or limit takes an answer only while the operator is asked about it
  take-back ANSWER [REASON]         for whoever may answer the action: take back an answer to it, by the number that reply
                                    printed and the log shows, until work on the item goes on; the action is open again
  action pass ID [--for NUMBER] REASON
                                    for the orchestrator: let an action that was reviewed and did not pass through to
                                    the operator; where actions are for the orchestrator first, REASON is one line that
                                    says what only the operator has for it, and marks it only you for good;
                                    for an allow it is the reason;
                                    for the question of a gate REASON is yes or no, which is recommended, and then why in
                                    one or two sentences
  action withdraw ID [--for NUMBER] REASON
                                    for the orchestrator: end such an action, or an allow that the operator does not have
                                    yet; its step runs again with the reason
  action resolve ID [--until TIME] [--for NUMBER] REASON
                                    for the orchestrator: say what was done about a blocker or limit; one that Satelle
                                    found stays with that until its cause is gone, and any other ends; one about an item
                                    that stands still needs --until and a TIME such as 2026-12-24T15:00, is closed until
                                    then, and is for the operator alone once it was put off three times
  seen N                            say that you saw what status names with this number: for running settings that a commit
                                    ended also for the orchestrator, and else for a person
  explain N --story ID REASON       say to which story a commit belongs that status names with this number, because it
                                    reached the branch without one; said again, the last word counts
  explain N --meant REASON          say that such a commit was meant to come without a story
  exception begin REPOSITORY --for TIME REASON
                                    for a person with the right answer: let the sessions that a person opened run what
                                    REPOSITORY owns by owns.toml, for TIME, such as 90m, and no longer than that file
                                    allows; a request to bring REPOSITORY into line is raised with it, and waits for the
                                    end; while the hub does not answer, it holds on this machine
  exception end WHAT                for the same or the orchestrator: end it, and say what was changed; one whose time is
                                    over has ended by itself, and still takes WHAT
  message tell ID [TEXT]            for whoever may ask: leave the orchestrator a message about an item, open or ended,
                                    with one argument or standard input as the words; it prints the number of the message
                                    and changes nothing else; what the orchestrator leaves is a note for the agent that
                                    works on the item, and waits for no answer
  message answer NUMBER [TEXT]      for the orchestrator: answer that message
  message decline NUMBER --affects WHAT REASON
                                    for the orchestrator: decline it; WHAT is one line that names what else would be
                                    affected
  message write ID [TEXT]           for a person of the factory or the orchestrator: write to whoever asked for the item
                                    outside, with one argument or standard input as the words; it prints the number
                                    of the message
  message ask FACTORY [TEXT]        for a person of the factory or the orchestrator: ask another factory, which satelle.toml
                                    names under factories, with one argument or standard input as the words; it prints
                                    the number of the question, and satelle status lists the answer once it is there
  message read NUMBER               for the same: mark the answer of another factory with that number as read; with the
                                    number of a question, end it, so that no more is read of it
  message receive ID --way WAY --id WAY-ID --from WHO [--to WHO] [TEXT]
                                    add what somebody outside wrote to an item, open or ended; WAY is a word for how
                                    it came and WAY-ID is its ID there, and the same two are added once
  message take WAY                  give out the oldest message that waits to go by WAY, as JSON, and never again; it
                                    prints nothing when none waits
  message sent NUMBER [--id WAY-ID]
                                    say that the way took the message, and which ID it has there
  message delivered NUMBER          say that the message arrived
  message failed NUMBER REASON      say that the message did not get there, and why
  start QUEUE [--for NUMBER]        start a queue that waits for you, or for more items
  setting [--machine MACHINE]       show the running settings, who set each and when; with --machine those that hold on
                                    that machine
  setting KEY=VALUE... [--machine MACHINE] REASON
                                    for whoever may answer for the factory, and for the orchestrator: change running
                                    settings, for the factory or for one machine, which goes before; KEY= takes one
                                    back. It holds on every machine within a minute, and what runs goes on
  schedule start NAME [--machine MACHINE]
                                    start the task of a schedule now: on each machine that serves when it has one for
                                    each machine, and with --machine only on that one
  schedule hold NAME REASON         start no more tasks of that schedule; one that goes on is finished
  schedule unhold NAME              let that schedule go on; what fell due meanwhile is left out
  login [--device] URL              sign this machine in to a server; you confirm it in a browser;
                                    --device signs it in only for work
  login URL --key [--key-from COMMAND]
                                    sign this machine in with a key and nobody present; the private half is in
                                    SATELLE_AGENT_SIGNIN_KEY, or is what COMMAND prints
  logout [URL]                      revoke that sign-in
  key new NAME --to COMMAND [[--work] --factory FACTORY] [URL]
                                    make a key that signs machines in as you; you confirm it in a browser, and
                                    COMMAND takes the private half on its standard input;
                                    with --work it signs machines in only to work for FACTORY, and nobody confirms it
                                    where the page Members of FACTORY allows that and you have the right change
  key ls [URL]                      list your keys
  key revoke NAME [URL]             revoke a key, and end the sign-ins that were made with it
  worker MACHINE [--trust] [--tools]
                                    make the machine with that ssh name a worker of this factory, or mend one: the
                                    program, factory, repositories, sign-in, join and service, and a check of each
                                    tool and agent; --trust lets an agent program there trust the folder of the
                                    factory; --tools installs there what is missing of tools.toml, for Satelle alone
  machine check MACHINE             have the whole machine check run on that machine of the factory now, and print each part
                                    with passed or failed, and what was found; only a machine whose check has passed gets
                                    work, and a check that satelle.toml names keeps away only the work that it names
  machine tools                     install on this machine each tool of the applied tools.toml that is missing or of another
                                    version, for Satelle alone, and print a line for each; it needs no ssh and no server
  machine changed MACHINE ID [--for NUMBER] REASON
                                    say that what MACHINE lacked for the story has changed; the steps and gates of the
                                    story that status shows as kept from it can go there again
  worker --here                     the half of it on that machine, which satelle worker MACHINE runs over ssh
  worker --start                    start as a worker of a factory with nobody present: bring the factory, its
                                    repositories and its tools, join, and serve; the image runs this, and
                                    RUN.md names the variables that it reads; it needs a key in
                                    SATELLE_AGENT_SIGNIN_KEY; variables with FACTORY_1_, FACTORY_2_ and so on before
                                    their names start it for several factories, which are kept apart, and satelle
                                    status then says for each whether it is well
  worker --in N COMMAND...          where such a worker runs: do that satelle command in the factory with the number N
  join [URL] [--as lead|work|own|watch] [--no-service]
                                    register this factory at the hub of the server, which then keeps its ledger, and set up
                                    the service that works for it; --no-service only registers it. --as says what this
                                    machine does, and a terminal asks for it: lead can be prime and works, work takes
                                    any step, own only steps of stories that you contribute to, and watch none. Run
                                    again, it changes that. Only lead reads the whole ledger, and a machine that
                                    does not hold it asks the server for what its work needs
  hand-back                         be prime only when no other machine can be, until join is run again
  lead MACHINE                      make that machine of the factory the prime, and wait up to two minutes until it is;
                                    for somebody with the right manage or the orchestrator
  serve                             do the work, until it is stopped; of the machines of one factory
                                    the prime hands the work out, and each does what it joined for
  service install [--replace] [--give-way on|off]
                                    make satelle a service of your user, which works for every factory given to it,
                                    also when the machine has started again; run again, it mends what is not right;
                                    --replace makes a service that runs another copy of satelle run this one;
                                    --give-way off gives what a serve starts on this machine the same weight as your
                                    other programs, and on a lower one, as at first; it is kept, and for Linux only
  service remove                    take the service away, and leave the factories as they are
  service add [DIR]                 give the service the factory of DIR; join does that too
  service drop [DIR]                take that factory from the service
  service run                       be the service; systemd or launchd runs this
  role [NAME | --machine [MACHINE]]
                                    what the roles of machines are for, and which this machine has; with NAME what a
                                    machine with that role does, what it does not do and why, and what it takes; with
                                    --machine which roles MACHINE has, or this one, where they come from, what it takes
                                    and leaves, and what it joined for, which is something else than a role: the word lead
                                    is in both. It makes no state and starts no agent, and works in a checkout of each
                                    repository that a factory given to the service of this machine names
  status                            what needs a person, what is stopped, what runs and what waits, in the categories of
                                    the web, with the detail; where the factory names a pool, also its machines
  log [ID]                          the ledger, or what it has of an item, or of a blocker or limit by its number
  attachment NUMBER NAME FILE       write what somebody added to an answer, a message or a request to the new file FILE;
                                    NUMBER is the one that the log shows for it, and NAME that of the attachment
  fetch [factory]                   for the command of a step or its agent: bring the newest branches of the repository of
                                    the story, or of the factory, from its git remote into the checkout, as origin/main;
                                    it pushes nothing, and takes no address; on a machine started with worker --start
                                    satelle serve fetches, and the command gets no sign-in
  brief [--hook PROGRAM]            for an agent session that opens here: which factory this is, what waits for the
                                    orchestrator, which messages have no answer, and how a question is put to the
                                    operator; it prints nothing where no factory is, and nothing to what Satelle starts;
                                    --hook is for a hook of PROGRAM, whose input it reads on standard input, and prints
                                    the brief in the form that PROGRAM takes from it
  query [QUESTION]                  answer a question in JSON, given as one argument or on standard input, with one
                                    line of JSON; ask only for the part that you need:
                                    a range of numbers, here the events 1 to 20:
      satelle query '{"version":1,"parts":{"events":{"where":{"id":{"min":1,"max":20}},"give":["did","item"]}}}'
                                    the newest N, here 5 events:
      satelle query '{"version":1,"parts":{"events":{"give":["did","item"],"order":["-id"],"most":5}}}'
                                    single fields of the evidence, and not the whole of it:
      satelle query '{"version":1,"parts":{"events":{"where":{"did":"finished"},"give":["item","evidence.Gate","evidence.Verdict"],"order":["-id"],"most":5}}}'
  query [QUESTION] --follow | --wait TIME
                                    --follow goes on with a line for each change, until it is ended; --wait ends with
                                    the first change, or once TIME is over, such as 90s or 15m
                                    a machine that does not hold the whole ledger asks the server, but not with
                                    --follow or --wait, or to go on from an earlier answer
  query --server QUESTION           put a question to the hub of the server that this factory has joined, which answers it
                                    from its own rows, with at most 500 rows of a part, and print the answer in one line
  query --parts                     the parts that a question can name, and the fields of each
  install hooks                     put every hook that satelle has for each agent program into its files in this
                                    repository, or renew it; it names the line by which git ignores such a file
  github [connect | remove REPOSITORY | disconnect]
                                    say what this factory has at GitHub and what it lacks, and for each missing thing the
                                    next command or the address that a person opens; connect adds its own repository and
                                    those of its configuration, and takes none away; remove takes the one named
                                    OWNER/NAME out; disconnect ends the connection; each needs the right manage
  services                          ask the server that this factory has joined how each copy of its services does, whether
                                    satelle-hub answers and how far the live data of the factory is behind; it changes
                                    nothing; it ends with 0 when all is well, with 3 when a service has no copy that is
                                    heard, a copy that is heard has no database that answers, or satelle-hub does not
                                    answer, and with 1 when the server could not be asked
` + briefUsage() + ownsUsage() + automodeUsage() + `  doctor                            check everything, and change nothing
  help [factory | start], -h, --help
                                    list the commands; with factory print the page on what a factory is made of; with
                                    start print the page that leads from nothing to the first finished story; neither
                                    needs a factory or a network
  update                            put the newest release in the place of this program, and keep the one before
                                    beside it; a serve that runs goes on as the new one, and so does what it runs;
                                    an open screen goes on as the new one too
  version [--takes] [--state]       the version and the commit of this program; --takes says which work of a
                                    running serve it can take over; --state says which form of the kept state it
                                    can use

satelle COMMAND --help prints the help of each command, or of all that begin with that word, and does nothing else.
` + jsonUsage(takeJSON) + forMessage

var (
	Version = "dev"
	Commit  = ""
	Build   = "dev"
)

const (
	released   = "release"
	notNow     = 75
	forMessage = "--for NUMBER is for the orchestrator: the message that this is done for, which the ledger then names as the cause.\n"
)

var errUsage = errors.New("usage")

var ends = []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}

const byItself = 3 * time.Second

type call struct {
	ctx         context.Context
	out         io.Writer
	err         io.Writer
	in          io.Reader
	typed       bool
	given       *sending
	args        []string
	json        bool
	colours     bool
	key         string
	forMessage  uint64
	environment []string
	knows       func(words []string) bool
	commands    map[string]command
	opener      *host.Opener
}

func main() {
	if host.IsGh(os.Args[0]) {
		os.Exit(host.Gh(os.Args[1:]))
	}
	if len(os.Args) > 3 && os.Args[1] == host.Keeping {
		os.Exit(host.Keep(os.Args[2:]))
	}
	if len(os.Args) > 1 && !slices.Contains(os.Args[2:], asksHelp) {
		if name, _ := resolved(os.Args[1], os.Args[2:]); slices.Contains([]string{"serve", "service run", "worker"}, name) {
			if err := host.Closes(); err != nil {
				warned("other programs of this user can read this one: " + err.Error())
			}
			host.Readable()
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), ends...)
	defer stop()
	err := run(ctx, os.Args[1:], os.Stdout)
	os.Exit(reports(err, os.Stderr))
}

func reports(err error, to io.Writer) int {
	if errors.Is(err, errUsage) {
		fmt.Fprint(to, usage)
	} else if err != nil && !errors.As(err, new(endedThere)) {
		fmt.Fprintln(to, "satelle:", host.Veiled(err))
	}
	return exitCode(err)
}

func exitCode(err error) int {
	var later host.NotNow
	var worker workerEnded
	var there endedThere
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errUsage):
		return 2
	case errors.As(err, &later):
		return notNow
	case errors.As(err, &worker):
		return worker.code
	case errors.As(err, &there):
		return int(there)
	case errors.As(err, new(notWell)):
		return 3
	}
	return 1
}

func run(ctx context.Context, args []string, out io.Writer) error {
	c := call{ctx: ctx, out: out, err: os.Stderr, in: os.Stdin, typed: isTerminal(os.Stdin), given: &sending{}, colours: isTerminal(os.Stdout), environment: os.Environ(), key: host.Withhold(signInKey), knows: known, commands: commands}
	if len(args) == 0 {
		root, err := here()
		if err != nil || !isTerminal(os.Stdin) || !isTerminal(os.Stdout) {
			return errUsage
		}
		return c.screen(root)
	}
	name := args[0]
	args = args[1:]
	if name == host.FindsFiles {
		return host.Files(out, args)
	}
	if name == host.JudgesCommand && len(args) == 1 {
		return host.MayRun(os.Stdin, args[0])
	}
	if name == host.ChangesCommand && (len(args) == 0 || len(args) == 3) {
		return host.MayChange(ctx, os.Stdin, out, args)
	}
	if name == host.StopCommand && len(args) == 0 {
		return host.MayStop(ctx, os.Stdin, out, opener(name, args))
	}
	if name == host.GivesNotes && len(args) == 5 {
		return host.GiveNotes(os.Stdin, out, args)
	}
	if name == host.GivesGit {
		return host.GitCredential(ctx, args, os.Stdin, out)
	}
	if slices.Contains(args, asksHelp) {
		return helpOf(out, name, args)
	}
	name, args = resolved(name, args)
	c.opener = opener(name, args)
	c.opener.Ends = ctx
	if endsSoon(name) {
		defer c.endedByForce()()
	}
	if name != "newer" {
		defer heard(ctx, name, args)()
	}
	if do, ok := anywhere[name]; ok {
		c.args = args
		return do(c)
	}
	if slices.Contains(takeJSON, name) {
		c.json = slices.Contains(args, "--json")
		args = slices.DeleteFunc(args, func(a string) bool { return a == "--json" })
	}
	c.given.args = args
	c, err := c.with(name, args)
	if err != nil {
		return err
	}
	args = c.args
	if name == "serve" || name == "service run" {
		host.KeepFromChildren()
	}
	here, err := os.Getwd()
	if err != nil {
		return err
	}
	if do, ok := outside[name]; ok {
		return do(c, here)
	}
	do, ok := commands[name]
	if !ok || len(args) < do.least || do.most >= 0 && len(args) > do.most {
		return errUsage
	}
	if name == "status" {
		if s, err := host.GivenFactories(c.environment); err != nil {
			return err
		} else if s != nil {
			return c.severalStatus(s)
		}
	}
	if s, is := host.StillStarting(); is && name == "status" {
		return c.starting(s)
	}
	root, err := host.Find(here)
	if err != nil {
		return err
	}
	if err := c.does(root, name, do); err != nil || name != "doctor" && !slices.Contains(onlyRead, name) {
		return err
	}
	return host.Ended(ctx)
}

func endsSoon(name string) bool {
	_, does := commands[name]
	return does && name != "serve" || name == "query" || name == "brief" || name == "role"
}

func (c call) endedByForce() (done func()) {
	over := make(chan struct{})
	go func() {
		select {
		case <-over:
			return
		case <-c.ctx.Done():
		}
		select {
		case <-over:
			return
		case <-time.After(byItself):
		}
		if !c.given.away.Load() {
			os.Exit(reports(host.ErrEnded, os.Stderr))
		}
	}()
	return func() { close(over) }
}

func (c call) does(root, name string, do command) (err error) {
	if name == "doctor" {
		return c.doctor(root)
	}
	var f *host.Factory
	switch {
	case slices.Contains(onlyRead, name):
		f, err = host.Read(root, c.opener)
	case name == "serve":
		f, err = host.ToServe(root, c.opener)
	case name == "join":
		f, err = host.OpenToJoin(root)
	case slices.Contains(wholeLedger, name):
		f, err = host.Open(root)
	default:
		f, err = host.Record(root, c.opener)
	}
	if lacks := (host.NotWhole{}); errors.As(err, &lacks) {
		if f, err = nil, lacks; slices.Contains(asksServer, name) || forPrime(name) {
			f, err = host.Pull(c.ctx, root, c.args)
		} else {
			lacks.What = "satelle " + name
			err = lacks
		}
	}
	if err != nil {
		return err
	}
	defer f.Close()
	if err := host.Ended(c.ctx); err != nil && name != "serve" {
		return err
	}
	f.Tells(warned)
	if err := do.run(c, f); !errors.As(err, new(host.Elsewhere)) || !c.given.goes || !forPrime(name) {
		return err
	}
	return c.afar(f, name)
}

func warned(s string) { fmt.Fprintln(os.Stderr, "satelle:", s) }

func heard(ctx context.Context, name string, args []string) (done func()) {
	dir, err := os.Getwd()
	if err != nil {
		return func() {}
	}
	serves := name == "serve" || name == "service run" || name == "worker" && slices.Contains(args, "--start")
	done, err = host.HearSession(ctx, dir, serves)
	if err != nil {
		fmt.Fprintln(os.Stderr, "satelle: that this session is there cannot be written:", host.Veiled(err))
	}
	return done
}

func resolved(name string, args []string) (string, []string) {
	does := strings.Join(args, " ")
	switch {
	case does == installAutomode && slices.Contains(host.Automodes(), name), does == installBrief && slices.Contains(host.Briefed(), name), does == installOwns && slices.Contains(host.Asking(), name):
		return does, []string{name}
	case slices.Contains(groups, name) && len(args) != 0:
		return name + " " + args[0], args[1:]
	}
	return name, args
}

func known(words []string) bool {
	if len(words) == 0 {
		return true
	}
	name, _ := resolved(words[0], words[1:])
	_, first := anywhere[name]
	_, second := outside[name]
	_, third := commands[name]
	return first || second || third || name == host.FindsFiles || name == host.JudgesCommand || name == host.ChangesCommand || name == host.StopCommand || name == host.GivesNotes || name == host.GivesGit
}

func opener(name string, args []string) *host.Opener {
	if name == "query" && slices.Contains(args, "--follow") {
		name = ""
	}
	return &host.Opener{Command: name, Form: form(), Runs: version()}
}

func here() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return host.Find(dir)
}

func version() string {
	return cloud.Program{Version: Version, Commit: Commit, Build: Build}.String()
}

func form() string {
	if Build == released {
		return host.StateForm()
	}
	program, err := os.Executable()
	if err != nil {
		return version()
	}
	info, err := os.Stat(program)
	if err != nil {
		return version()
	}
	return fmt.Sprintf("%s, %d bytes of %s", host.StateForm(), info.Size(), info.ModTime().UTC().Format(time.RFC3339Nano))
}

func (c call) help() error {
	text := usage
	switch {
	case slices.Equal(c.args, []string{"factory"}):
		text = satelle.FactoryPage
	case slices.Equal(c.args, []string{"start"}):
		text = docs.Start
	}
	_, err := fmt.Fprint(c.out, text)
	return err
}

func (c call) version() error {
	switch {
	case len(c.args) == 0:
		_, err := fmt.Fprintln(c.out, version())
		return err
	case slices.Equal(c.args, []string{host.Takes}):
		_, err := fmt.Fprintln(c.out, host.Before, host.Form)
		return err
	case slices.Equal(c.args, []string{"--state"}):
		_, err := fmt.Fprintln(c.out, form())
		return err
	}
	return errUsage
}

var groups = []string{"story", "key", "service", "action", "schedule", "message", "process", "machine", "finding", "exception", "install"}

var anywhere = map[string]func(call) error{
	"help":    call.help,
	"-h":      call.help,
	"--help":  call.help,
	"version": call.version,
}

var outside = map[string]func(call, string) error{
	"init":            call.init,
	"check":           call.check,
	"newer":           call.newer,
	"login":           call.login,
	"logout":          call.logout,
	"update":          call.update,
	"query":           call.query,
	"services":        call.services,
	"key new":         call.keyNew,
	"key ls":          call.keyList,
	"key revoke":      call.keyRevoke,
	"worker":          call.worker,
	"service install": call.serviceInstall,
	"service remove":  call.serviceRemove,
	"service add":     call.serviceAdd,
	"service drop":    call.serviceDrop,
	"service run":     call.serviceRun,
	"brief":           call.brief,
	installHooks:      call.installHooks,
	"role":            call.role,
	installBrief:      call.installBrief,
	installOwns:       call.installOwns,
}

var onlyRead = []string{"story ls", "story show", "status", "log", "attachment", "machine tools", "fetch", "github"}

var wholeLedger = []string{"serve", "join"}

var asksServer = []string{"story ls", "story show", "status", "log", "finding new"}

type command struct {
	least, most int
	run         func(call, *host.Factory) error
}

var commands = map[string]command{
	"apply":             {0, -1, call.apply},
	"story new":         {1, 3, call.storyNew},
	"story revise":      {2, 2, call.storyRevise},
	"story tag":         {3, -1, call.storyTag},
	"story contributor": {3, 3, call.storyContributor},
	"request":           {0, 16, call.request},
	"hand-in":           {7, 9, call.handIn},
	"process ls":        {0, 0, call.processList},
	"process take":      {1, -1, call.processTake},
	"process decline":   {2, -1, call.processDecline},
	"story ls":          {0, 2, call.storyList},
	"story show":        {1, 1, call.storyShow},
	"move":              {2, -1, call.move},
	"hold":              {2, -1, call.hold},
	"unhold":            {1, -1, call.unhold},
	"order":             {1, -1, call.order},
	"answer":            {4, -1, call.answer},
	"ask":               {2, 2, call.ask},
	"raise":             {0, -1, call.raise},
	"finding new":       {2, 2, call.findingNew},
	"finding settle":    {2, 2, call.findingSettle},
	"begin":             {0, 1, call.begin},
	"leave":             {1, 1, call.leave},
	"reply":             {2, -1, call.reply},
	"take-back":         {1, -1, call.takeBack},
	"seen":              {1, 1, call.seen},
	"explain":           {3, -1, call.explain},
	"action pass":       {2, -1, call.actionPass},
	"action withdraw":   {2, -1, call.actionWithdraw},
	"action resolve":    {2, -1, call.actionResolve},
	"message tell":      {1, 2, call.messageTell},
	"message answer":    {1, 2, call.messageAnswer},
	"message decline":   {4, -1, call.messageDecline},
	"message write":     {1, 2, call.messageWrite},
	"message ask":       {1, 2, call.messageAsk},
	"message read":      {1, 1, call.messageRead},
	"message receive":   {7, 10, call.messageReceive},
	"message take":      {1, 1, call.messageTake},
	"message sent":      {1, 3, call.messageSent},
	"start":             {1, 1, call.start},
	"setting":           {0, -1, call.setting},
	"schedule start":    {1, 3, call.scheduleStart},
	"schedule hold":     {2, -1, call.scheduleHold},
	"schedule unhold":   {1, 1, call.scheduleUnhold},
	"machine check":     {1, 1, call.machineCheck},
	"machine tools":     {0, 0, call.machineTools},
	"machine changed":   {3, -1, call.machineChanged},
	"fetch":             {0, 1, call.fetch},
	"github":            {0, 2, call.github},
	"join":              {0, 4, call.join},
	"hand-back":         {0, 0, call.handBack},
	"lead":              {1, 1, call.lead},
	"serve":             {0, 0, call.serve},
	"status":            {0, 0, call.status},
	"log":               {0, 1, call.log},
	"attachment":        {3, 3, call.attachment},
	"doctor":            {0, 0, nil},

	"exception begin": {1, -1, call.exceptionBegin},
	"exception end":   {0, -1, call.exceptionEnd},

	"message delivered": {1, 1, call.messageDelivered},
	"message failed":    {2, -1, call.messageFailed},

	installAutomode: {1, 1, call.installAutomode},
}

func (c call) say(format string, args ...any) {
	fmt.Fprintf(c.out, strings.TrimRight(format, "\n")+"\n", args...)
}
