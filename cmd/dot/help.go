package main

import (
	"fmt"
	"strings"
)

type helpEntry struct {
	usage, description, options string
	format                      bool
}

// Exact paths only: help flags must not consume arguments or values of an
// operation. No workspace, credential, remote or transaction is opened.
var commandHelp = map[string]helpEntry{
	"clone": {"ADDRESS [DIRECTORY] [--confirm-instance UUID]", "Copy an entire Repository, or confirm an interrupted publication.", `ADDRESS                    USER@HOST:NAMESPACE/REPOSITORY.dot
DIRECTORY                  Destination (defaults to Repository name)
--workspace DIR            Alternative destination
--confirm-instance UUID    Confirm the exact published local instance`, true},
	"init": {"ADDRESS [DIRECTORY]", "Bind existing files to an empty remote Repository without creating Strands.", `ADDRESS                    USER@HOST:NAMESPACE/REPOSITORY.dot
DIRECTORY                  Destination (defaults to current directory)
--workspace DIR            Alternative destination`, true},
	"add": {"DIRECTORY", "Create a Strand and enroll one existing directory. Does not stage or commit files.", `DIRECTORY                  A single existing first-level directory
--workspace DIR            Alternative directory selector`, true},
	"checkout": {"[DIRECTORY] [--revision UUID]", "Retrieve an existing Strand by name, or check out an exact revision.", `DIRECTORY                  Strand directory (default inside a Strand)
--workspace DIR            Alternative directory selector
--revision UUID            Exact historical revision`, true},
	"update": {"[DIRECTORY]", "Advance one clean enrolled Strand to its verified remote HEAD.", `DIRECTORY                  Strand directory (required at Repository root)
--workspace DIR            Alternative directory selector`, true},
	"status": {"[DIRECTORY]", "Show the local Repository overview or a Strand's base and changes.", `DIRECTORY                  Strand directory (optional)
--workspace DIR            Alternative workspace selector
--format summary           Repository member counts`, true},
	"diff": {"[DIRECTORY] [--from UUID --to UUID | --from-version UUID --to-version UUID]", "Compare local changes or two accepted historical revisions/asset versions.", `--workspace DIR            Alternative workspace selector
--from UUID                Starting revision
--to UUID                  Ending revision
--from-version UUID        Starting asset version
--to-version UUID          Ending asset version
--remote PROFILE           Trusted history profile
--repository UUID          Detached history Repository (with --strand)
--strand UUID              Detached history Strand (with --repository)`, true},
	"log": {"[DIRECTORY] [--revision UUID] [--limit N]", "Read the accepted history of one Strand.", `--workspace DIR            Alternative workspace selector
--revision UUID            Exact inclusive history starting revision
--limit N                  Maximum revisions to return
--remote PROFILE           Trusted remote profile
--repository UUID          Detached history Repository (with --strand)
--strand UUID              Detached history Strand (with --repository)`, true},
	"show": {"[DIRECTORY] (--revision UUID | --asset UUID | --asset-version UUID | --transaction UUID) [--path PATH] [--output FILE]", "Inspect a precise historical revision, asset, asset version or transaction.", `--workspace DIR            Alternative workspace selector
--revision UUID            Revision selector
--asset UUID               Asset selector
--asset-version UUID       Asset version selector
--transaction UUID         Transaction selector
--path PATH                Select file within a revision
--output FILE              Write verified raw bytes (not with --format)
--remote PROFILE           Trusted remote profile
--repository UUID          Detached history Repository (with --strand)
--strand UUID              Detached history Strand (with --repository)`, true},
	"freeze": {"[DIRECTORY]", "Freeze all current effective changes for independent review, without submission.", `--workspace DIR            Alternative workspace selector
                           Use JSON to obtain the full review binding`, true},
	"commit": {"[DIRECTORY] [-m MESSAGE] [--context TEXT] [--expect INPUT_DIGEST]", "Submit one Strand's changes directly to the Authority.", `-m, --message MESSAGE      Exact commit message
--context TEXT             Optional context (requires message)
--expect INPUT_DIGEST      Commit only exact reviewed input (not asset digest)
--workspace DIR            Alternative workspace selector`, true},
	"restore": {"[DIRECTORY] --expect-base UUID", "Discard unsubmitted changes to one Strand and restore the protected local Base.", `--expect-base UUID         Required exact base_revision_id from dot status
--workspace DIR            Alternative workspace selector
                           Preserves ignored files; refuses pending commits`, true},
	"result": {"[DIRECTORY] --pending\n   or: dot result --remote PROFILE --authority BINDING --repository UUID --strand UUID --owner UUID --request UUID", "Query the original request; reconcile a local pending result only on verified response.", `--pending                  Query the local original pending request
--workspace DIR            Alternative workspace selector
--remote PROFILE           Trusted remote profile
--authority BINDING        Original authority binding (detached)
--repository UUID          Original Repository (detached)
--strand UUID              Original Strand (detached)
--owner UUID               Original request owner (detached)
--request UUID             Original request ID (detached)`, true},
	"resolve": {"[DIRECTORY] --pending\n   or: dot resolve --remote PROFILE --authority BINDING --repository UUID --strand UUID --owner UUID --request UUID", "Resolve the original request; can permanently reject one that has not arrived. Query result first.", `--pending                  Resolve the local original pending request
--workspace DIR            Alternative workspace selector
--remote PROFILE           Trusted remote profile
--authority BINDING        Original authority binding (detached)
--repository UUID          Original Repository (detached)
--strand UUID              Original Strand (detached)
--owner UUID               Original request owner (detached)
--request UUID             Original request ID (detached)`, true},
	"verify": {"--remote PROFILE --repository UUID --strand UUID\n   or: dot verify --authority", "Verify authorized Strand history, or verify a fenced Authority offline.", `--remote PROFILE           Trusted remote profile
--repository UUID          Repository identity
--strand UUID              Strand identity
--authority                Authority host only; requires offline fence`, true},
	"verify --authority": {"", "Verify a properly fenced Authority offline; requires the dedicated verifier configuration.", "", true},
	"remote":             {"status --remote PROFILE", "Query an authenticated SSH profile.", "status                     Check identity and advertised capabilities", false},
	"remote status":      {"--remote PROFILE [--features principal_retirement|commit_metadata]", "Check authenticated remote identity, database availability and capabilities.", "--remote PROFILE           Trusted SSH profile\n--features principal_retirement  Opt in to retirement capability discovery\n--features commit_metadata  Opt in to ordinary catalog capability discovery", true},
	"repository":         {"catalog --remote PROFILE (--name NAME | --repository UUID)", "Read a remote Repository catalog.", "catalog                    List authorized Strands and their pins", false},
	"repository catalog": {"--remote PROFILE (--name NAMESPACE/NAME | --repository UUID) [--features commit_metadata]", "Read one complete authorized Repository catalog.", `--remote PROFILE           Trusted ordinary SSH profile
--name NAMESPACE/NAME       Repository name
--repository UUID          Alternative Repository ID
--features commit_metadata  Include latest revision metadata (opt-in)`, true},
	"strand": {"list [--remote PROFILE] [--repository UUID]", "Discover authorized remote Strands. Use dot add to create a Strand.", "list                       List Strands", false},
	"strand list": {"[--remote PROFILE] [--repository UUID]", "Discover Strands in the local Repository or a remote authorized scope.", `--remote PROFILE           Trusted SSH profile
--repository UUID          Optional Repository filter`, true},
	"admin": {"<command>", "Manage authorized resources and local Authority administration.", `list/grant/revoke          Repository grants
namespace create/list       Namespace inventory
repository create/list      Repository inventory
principal create/list/key   Principal and ordinary SSH keys
authority grant/list/revoke Authority host management enrollment (root only)
registry verify            Verify local repository registry`, false},
	"admin list": {"--remote PROFILE --repository UUID", "List Repository grants.", `--remote PROFILE           Trusted authorized profile
--repository UUID          Repository to inspect`, true},
	"admin grant": {"--remote PROFILE --repository UUID --principal UUID --role admin|operator", "Grant a Principal a Repository role (requires Repository Admin).", `--remote PROFILE           Trusted authorized profile
--repository UUID          Repository ID
--principal UUID           Principal ID
--role ROLE                admin or operator`, true},
	"admin revoke": {"--remote PROFILE --repository UUID --principal UUID", "Revoke a Principal's Repository grant.", `--remote PROFILE           Trusted authorized profile
--repository UUID          Repository ID
--principal UUID           Principal ID`, true},
	"admin namespace": {"<create|list>", "Manage namespaces.", `create                     Create a namespace
list                       List namespaces (remote management)`, false},
	"admin namespace create": {"--name NAME [--remote ADMIN_PROFILE]", "Create a namespace locally as root or via remote management.", `--name NAME                Namespace name
--remote ADMIN_PROFILE     Optional management profile (otherwise host root)`, true},
	"admin namespace list": {"--remote ADMIN_PROFILE", "List namespaces through the management channel.", "--remote ADMIN_PROFILE     Trusted management profile", true},
	"admin repository": {"<create|list>", "Manage Repository inventory.", `create                     Create a Repository
list                       List repositories`, false},
	"admin repository create": {"--name NAMESPACE/NAME --admin UUID [--remote ADMIN_PROFILE]", "Create an empty Repository and grant its initial Admin.", `--name NAMESPACE/NAME       Unique Repository name
--admin UUID               Initial Admin Principal
--remote ADMIN_PROFILE     Optional management profile (otherwise host root)`, true},
	"admin repository list": {"--remote ADMIN_PROFILE [--namespace NAME]", "List repositories through the management channel.", `--remote ADMIN_PROFILE     Trusted management profile
--namespace NAME           Optional namespace filter`, true},
	"admin principal": {"<create|list|list-retired|retire|key>", "Manage Principals and ordinary SSH keys.", `create                     Create identity without Repository grants
list                       Page active Principals
list-retired               Page retired Principals
retire                     Disable a Principal without deleting history
key                        Manage ordinary SSH keys`, false},
	"admin principal create": {"--name LABEL [--remote ADMIN_PROFILE]", "Create a stable Principal identity without automatic Repository grants.", `--name LABEL               Display label
--remote ADMIN_PROFILE     Optional enabled management profile (otherwise host root)`, true},
	"admin principal list": {"[--limit N] [--after UUID] [--remote ADMIN_PROFILE]", "Page the Principal directory.", `--limit N                  Page size (1–4096)
--after UUID               Continue after the UUID cursor
--remote ADMIN_PROFILE     Optional enabled management profile (otherwise host root)`, true},
	"admin principal list-retired": {"--remote ADMIN_PROFILE [--limit N] [--after UUID]", "Page the retired Principal directory.", `--remote ADMIN_PROFILE     Trusted management profile
--limit N                  Page size (1–4096)
--after UUID               Continue after the UUID cursor`, true},
	"admin principal retire": {"--remote ADMIN_PROFILE --principal UUID --confirm UUID", "Disable an eligible Principal; retain its identity and history.", `--remote ADMIN_PROFILE     Trusted management profile
--principal UUID           Exact target
--confirm UUID             Repeat the same target UUID`, true},
	"admin principal key": {"<add|list|revoke>", "Manage ordinary SSH public keys, not Authority management enrollment.", `add                        Register a public key
list                       List public keys
revoke                     Revoke an ordinary key`, false},
	"admin principal key add": {"--principal UUID --key-file FILE [--remote ADMIN_PROFILE]", "Register an ordinary SSH public key.", `--principal UUID           Target Principal
--key-file FILE            SSH public key file
--remote ADMIN_PROFILE     Optional enabled management profile (otherwise host root)`, true},
	"admin principal key list": {"[--principal UUID] [--remote ADMIN_PROFILE]", "List ordinary SSH keys; remote management requires a Principal.", `--principal UUID           Target Principal (required with --remote)
--remote ADMIN_PROFILE     Optional enabled management profile (otherwise host root)`, true},
	"admin principal key revoke": {"--principal UUID --fingerprint SHA256:... [--remote ADMIN_PROFILE]", "Revoke an ordinary SSH public key.", `--principal UUID           Target Principal
--fingerprint SHA256:...   Exact public key fingerprint
--remote ADMIN_PROFILE     Optional enabled management profile (otherwise host root)`, true},
	"admin authority": {"<grant|list|revoke>", "Manage Authority management enrollment, only as local host root.", `grant                      Add a management public key
list                       List management enrollments
revoke                     Revoke management enrollment`, false},
	"admin authority grant": {"--principal UUID --key-file FILE", "Enroll a Principal's management SSH public key (Authority host root only).", `--principal UUID           Target Principal
--key-file FILE            SSH public key file`, true},
	"admin authority list": {"", "List management enrollments (Authority host root only).", "", true},
	"admin authority revoke": {"--principal UUID [--fingerprint SHA256:...]", "Revoke management enrollment (Authority host root only).", `--principal UUID           Target Principal
--fingerprint SHA256:...   Optional exact management key fingerprint`, true},
	"admin registry":        {"verify", "Inspect a local Repository registry.", "verify                     Verify integrity", false},
	"admin registry verify": {"", "Verify the local Repository registry from inside its directory.", "", false},
}

func commandHelpText(args []string) (string, bool) {
	if len(args) < 2 || (args[len(args)-1] != "-h" && args[len(args)-1] != "--help") {
		return "", false
	}
	name := strings.Join(args[:len(args)-1], " ")
	entry, ok := commandHelp[name]
	if !ok {
		return "", false
	}
	usage := "Usage: dot " + name
	if entry.usage != "" {
		usage += " " + entry.usage
	}
	if entry.format {
		usage += " [--format human|json|jsonl]"
	}
	text := usage + "\n\n" + entry.description + "\n\nOptions:\n"
	if entry.options != "" {
		for _, row := range strings.Split(entry.options, "\n") {
			text += fmt.Sprintf("  %s\n", row)
		}
	}
	if entry.format {
		text += "  --format FORMAT            Output human, json or jsonl (default human)\n"
	}
	text += "  -h, --help                 Show this command's help\n"
	return text, true
}
