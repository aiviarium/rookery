// Package cli is the `rookery` command line. Every command that reaches
// Rookery is a Sparrow client: through the hub after an OIDC sign-in, or
// through the local socket on the server itself. Output is for people by
// default and JSON with --json; errors say what failed and what to try.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/serve"
	"github.com/aiviarium/rookery/rookery/state"
)

// Wiring is what cmd/rookery gives the CLI: the platform's implementation,
// which the domain does not import.
type Wiring struct {
	// NewSecretKey returns a new sealing key in its file format.
	NewSecretKey func() string
	// ServePlugins adds the plugin manager, the extension host and the
	// plugins' records to `rookery serve` before it starts.
	ServePlugins func(ctx context.Context, st *state.Store, c *config.Server, o *serve.Options) error
	// EvaluatePlugin reads the plugin in a folder and evaluates its
	// definition, for `rookery plugin check`; nil evaluates it with
	// plugindef.ReadDir.
	EvaluatePlugin func(ctx context.Context, dir string) (*plugindef.Evaluation, error)
}

// Env is where a command runs.
type Env struct {
	Stdin          io.Reader
	Stdout, Stderr io.Writer
	Version        string
	// Commit is the commit the program was built from, set at link time
	// with the version.
	Commit string
	Wiring Wiring
	// Hub, if set, replaces how commands reach the hub (tests).
	Hub Connector
	// flagSet, if set, is given each flag set a command makes (the
	// command reference, help.go).
	flagSet func(*flag.FlagSet)
	// local is the global --local: every command dials rookery serve's
	// local socket instead of the hub.
	local bool
}

type command struct {
	name, args, summary string
	run                 func(ctx context.Context, e *Env, args []string) error
}

func commands() []command {
	return []command{
		{"login", "[--hub URL --pin PIN [--ca FILE]] [--device]", "sign in to the hub through its identity provider", runLogin},
		{"logout", "", "forget this machine's sign-in", runLogout},
		{"host list", "[--json] [--local]", "list the hosts", runHostList},
		{"host invite", "NAME [--type T] [--feature F] [--label K=V] [--cloud-init] [--local]", "add a host that joins with a one-time invite", runHostInvite},
		{"host add", "NAME [USER@]ADDRESS [--key F] [--password-stdin]", "enrol a host over SSH, once", runHostAdd},
		{"host join", "INVITE|- [--agent NAME]", "enrol this host with an invite (as root on the host)", runHostJoin},
		{"host rehome", "--hub URL", "point this host at another hub (as root on the host; no invite)", runHostRehome},
		{"host status", "HOST [--json]", "who a host is and how it is doing", runHostStatus},
		{"host update", "HOST...|--all [--force] [--no-follow]", "update hosts' rookeryd to the server's build, as a job", runHostUpdate},
		{"host auto-update", "[on|off]", "whether hosts' rookeryd is updated as they link (on unless turned off)", runHostAutoUpdate},
		{"host upgrade", "HOST", "upgrade a host's packages and show the output", runHostUpgrade},
		{"host reboot", "HOST [--force]", "reboot a host", runHostReboot},
		{"host remove", "HOST [--destroy-machine]", "remove a host, and with --destroy-machine the machine it runs on", runHostRemove},
		{"apply", "HOST [--check] [--tag T] [--no-follow] [--local]", "apply a host's profile and follow the job", runApply},
		{"host apply", "HOST [--check] [--tag T] [--no-follow]", "the same as apply", runApply},
		{"rollout", "[--host H] [--type T] [--batch N] [--stop-on-failure] [--local]", "apply many hosts, a batch at a time", runRollout},
		{"profile show", "HOST [--revision N] [--json] [--local]", "a host's profile", runProfileShow},
		{"profile history", "HOST [--limit N] [--json] [--local]", "the revisions of a host's profile, newest first", runProfileHistory},
		{"profile restore", "HOST REVISION [--local]", "store a new revision that restores an earlier one", runProfileRestore},
		{"profile set", "HOST [--type T] [--feature F[:K=V,..]] [--setting K=V] [--secret F:NAME] [--clear-secret F:NAME] [--keep] [--local]", "store a new revision of a host's profile", runProfileSet},
		{"profile features", "[--json] [--local]", "the features a profile can hold", runProfileFeatures},
		{"provisioner list", "[--json]", "the provisioners nests offer, and how many machines each holds", runProvisionerList},
		{"provisioner check", "PROVISIONER", "ask the engine whether the provisioner can be used", runProvisionerCheck},
		{"machine list", "[--json]", "the machines provisioners made", runMachineList},
		{"machine create", "NAME --provisioner P [K=V...] [--type T] [--feature F]", "make a machine that joins as a host and is applied", runMachineCreate},
		{"machine delete", "NAME [--no-follow]", "destroy a machine and remove its host", runMachineDelete},
		{"machine retry", "NAME [--no-follow]", "repeat the failed work of a failed machine: make it again from where it stopped, or remove it again", runMachineRetry},
		{"machine start", "NAME", "start a machine", machinePower(true)},
		{"machine stop", "NAME", "stop a machine", machinePower(false)},
		{"machine exec", "NAME -- COMMAND...", "run a command in a machine through its engine", runMachineExec},
		{"machine logs", "NAME [-n N] [--follow]", "a machine's console or log", runMachineLogs},
		{"machine seed", "NAME --binary-url URL --sha256 HEX [--out FILE]", "a cloud-init seed that joins a machine made elsewhere", runMachineSeed},
		{"service list", "[--host H] [--json]", "the services on hosts' Docker engines", runServiceList},
		{"service show", "SERVICE [--host H] [--json]", "a service, its containers and its latest spec", runServiceShow},
		{"service create", "NAME --host H (--image IMAGE [...] | --file SPEC) [--deploy]", "make a service at revision 1", runServiceCreate},
		{"service edit", "SERVICE [--file SPEC | --image IMAGE ...] [--deploy]", "save a new revision of a service's spec, in EDITOR without flags", runServiceEdit},
		{"service deploy", "SERVICE [--revision N] [--pull] [--no-follow]", "deploy a revision of a service, as a job", runServiceDeploy},
		{"service rollback", "SERVICE [--revision N] [--no-follow]", "deploy an earlier revision", runServiceRollback},
		{"service revisions", "SERVICE [--json]", "a service's revisions, newest first", runServiceRevisions},
		{"service start", "SERVICE [--no-follow]", "start a service's containers", serviceAct("start")},
		{"service stop", "SERVICE [--no-follow]", "stop a service's containers", serviceAct("stop")},
		{"service restart", "SERVICE [--no-follow]", "restart a service's containers", serviceAct("restart")},
		{"service logs", "SERVICE [-n N] [--follow]", "a service's container logs", runServiceLogs},
		{"service remove", "SERVICE [--keep-volumes | --delete-volumes] [--no-follow]", "take a service down and forget it", runServiceRemove},
		{"service secret", "NAME < VALUE", "set a secret services take in their environment, from standard input", runServiceSecret},
		{"volume list", "--host H [--all] [--sizes] [--json]", "the volumes on a host's Docker engine", runVolumeList},
		{"volume create", "NAME --host H [--owner UID:GID] [--no-keep]", "make a volume labelled as Rookery's", runVolumeCreate},
		{"volume remove", "NAME --host H", "remove a volume nothing mounts", runVolumeRemove},
		{"volume prune", "--host H [--dry-run] [--json]", "remove Rookery's volumes that nothing mounts", runVolumePrune},
		{"job watch", "ID [--local]", "follow a job's log until it ends", runJobWatch},
		{"health", "[--json] [--bundle FILE]", "what is wrong with the server, its hosts and plugins, causes first; --bundle writes a redacted diagnostics bundle", runHealth},
		{"plugin list", "[--json]", "the plugins, built in and installed, and whether they run", runPluginList},
		{"plugin check", "DIR [--json]", "check a plugin's manifest, evaluate its definition and print what it contributes", runPluginCheck},
		{"plugin key new", "FILE", "make a key to sign plugins with, and print its public key", runPluginKeyNew},
		{"plugin sign", "DIR --key FILE", "evaluate a plugin and sign its digest into DIR/plugin.sig", runPluginSign},
		{"plugin review", "SOURCE PLUGIN... [--commit C] [--json]", "what installing plugins of a source would accept", runPluginReview},
		{"plugin install", "SOURCE/PLUGIN... | SOURCE PLUGIN... [--yes] [--no-follow]", "review plugins of a source and install them at its commit", runPluginInstall},
		{"plugin search", "SOURCE [TEXT] [--installed|--available] [--limit N]", "a source's plugins, with whether each is installed", runPluginSearch},
		{"plugin uninstall", "PLUGIN [--no-follow]", "remove a plugin", runPluginUninstall},
		{"plugin enable", "PLUGIN", "turn a plugin on", pluginEnable(true)},
		{"plugin disable", "PLUGIN", "turn a plugin off", pluginEnable(false)},
		{"plugin source list", "[--json]", "the plugin sources and the commits they are pinned to", runPluginSourceList},
		{"web status", "[--json]", "the web build the hub serves, its source and the versions kept", runWebStatus},
		{"web source set", "URL [--sha256 HEX] [--sha256-url URL]", "set where the web build is fetched from", runWebSourceSet},
		{"web source remove", "", "remove the web source", runWebSourceRemove},
		{"web check", "[--json]", "fetch the web source's archive and keep it as the candidate", runWebCheck},
		{"web accept", "DIGEST | --yes", "unpack the candidate as a new version and serve it", runWebAccept},
		{"web upload", "FILE|- [--sha256 HEX]", "unpack a tar.gz archive from here as a new version and serve it", runWebUpload},
		{"web use", "VERSION", "serve a version the server keeps, such as the one before", runWebUse},
		{"user list", "[--json] [--local]", "the issuer's accounts, with their state", runUserList},
		{"user invite", "EMAIL --name NAME [--mail]", "add a person at the issuer", runUserInvite},
		{"user deactivate", "ACCOUNT", "stop an account from signing in", userAction("deactivate", "ACCOUNT", setActive(false))},
		{"user reactivate", "ACCOUNT", "let a deactivated account sign in again", userAction("reactivate", "ACCOUNT", setActive(true))},
		{"user remove", "ACCOUNT", "remove an account from the issuer", userAction("remove", "ACCOUNT", userRemove)},
		{"user reset", "ACCOUNT [--mail]", "start a password reset, and print the link or have it mailed", userAction("reset", "ACCOUNT [--mail]", userReset)},
		{"plugin source add", "folder|git LOCATION [--ref REF | --releases [--release-url URL]] [--trust KEY]...", "add a plugin source and read it", runPluginSourceAdd},
		{"plugin source upload", "NAME|SOURCE PATH", "upload a folder's files as a plugin source, or a folder source an upload made, and read it", runPluginSourceUpload},
		{"plugin source trust", "SOURCE [KEY...]", "set the keys a source's plugins must be signed by; none to trust any reviewed plugin", runPluginSourceTrust},
		{"plugin source set", "SOURCE --releases [--release-url URL] | --ref REF", "switch a git source between a ref and its releases in place, keeping its plugins' features and config", runPluginSourceSet},
		{"plugin source check", "[SOURCE]", "look for newer commits; installs nothing", runPluginSourceCheck},
		{"plugin source accept", "SOURCE COMMIT|VERSION [--yes]", "review a newer commit or release, move the source to it and update its plugins", runPluginSourceAccept},
		{"plugin source remove", "SOURCE", "remove a source no plugin is installed from", runPluginSourceRemove},
		{"run", "HOST PLUGIN/FEATURE.ACTION [K=V...] [--json]", "call an action of a feature on a host", runRun},
		{"exec", "HOST [--as ACCOUNT] -- COMMAND...", "run a command on a host to its end", runExec},
		{"session", "list|open|attach|screen|write|output|close HOST ...", "terminals and processes on a host", runSession},
		{"file", "put|get|ls|rm|mv HOST ...", "files on a host", runFile},
		{"forward", "HOST [PORT|NAME] [--listen ADDR]", "reach a port a host's features declare, from this machine through the hub; without a port, list them", runForward},
		{"desktop", "HOST [--listen ADDR] [--print]", "open a host's remote desktop in this system's RDP client, through the hub", runDesktop},
		{"unit", "list|show|start|stop|restart|... HOST [UNIT]", "a host's systemd units", runUnit},
		{"logs", "HOST [--unit U] [-n N] [--follow]", "a host's journal", runLogs},
		{"hostd", "[--single DIR]", "run rookeryd, the host's node (the rookeryd unit runs this)", runHostd},
		{"terminals-holder", "--dir DIR [--build SHA256]", "keep an account's terminals for rookeryd, which starts this", runTerminalsHolder},
		{"box", "status|exec|run|queue|open|desktop|mcp", "on a host: reach rookeryd over its socket, queue heavy commands, open URLs, and use the desktop and its MCP tools", runBox},
		{"mesh join", "TOKEN [--system] [--no-login] [--device]", "join the mesh with an invite, and sign in", runMeshJoin},
		{"mesh invite", "--name NAME [--uses N] [--expires D] [--local] [--json]", "make a one-time invite to the mesh", runMeshInvite},
		{"mesh status", "[--json]", "this machine's place on the mesh", runMeshStatus},
		{"mesh proxy", "[--listen ADDR]", "a SOCKS5 proxy onto the mesh, for a browser", runMeshProxy},
		{"mesh ca init", "[--dir DIR] [--overlay CIDR]", "make the offline CA on this machine", runMeshCAInit},
		{"mesh ca export", "--out PATH [--server ADDR | --dir DIR]", "copy the offline CA somewhere safe", runMeshCAExport},
		{"mesh keygen", "[--out FILE]", "make this host's Nebula key once and print its public key", runMeshKeygen},
		{"mesh daemon", "--config FILE", "run Nebula with a TUN device (the rookery-mesh unit runs this)", runMeshDaemon},
		{"server install", "[root@ADDRESS] [--plan] [--yes] [...]", "install a Rookery server, here or over SSH", runServerInstall},
		{"server firewall", "confirm|revert", "keep or remove the host firewall the install applied", runServerFirewall},
		{"server status", "[--json]", "what runs on this server and what is unhealthy; from another machine, its version and the newest release", runServerStatus},
		{"server check", "[--local]", "look for a newer release now", runServerCheck},
		{"server upgrade", "[--to VERSION] [--force] [--via-hub] [--no-follow]", "upgrade the server to a release, through the hub from here, or on the server as root", runServerUpgrade},
		{"server upgrade-apply", "", "the upgrade rookery serve asked for (the rookery-upgrade unit runs this)", runServerUpgradeApply},
		{"server upgrader", "--project DIR", "watch a Docker project for the server's upgrade request and recreate its services", runServerUpgrader},
		{"server refresh", "", "bring the units and Bun in step with this program, after an upgrade replaced it", runServerRefresh},
		{"server backup", "[--out FILE] [--local]", "write a backup of the server (its state, the mesh's CA certificates and the keys that open them); it holds secrets", runServerBackup},
		{"server backup upload", "FILE [--local]", "keep a local backup archive in the server's backups folder", runServerBackupUpload},
		{"server backup list", "[--json] [--local]", "list the backups in the server's backups folder, newest first", runServerBackupList},
		{"server restore", "ARCHIVE [--force] [--keep-address]", "restore a backup on this server (root on the server); it checks every file first and puts the old files back if the server does not come up", runServerRestore},
		{"server restore-here", "NAME [--no-follow] [--local]", "restore a backup from the server's backups folder, keeping this machine's address", runServerRestoreHere},
		{"server first-admin", "", "make the invite for the first administrator while none is active, on the server's local socket (root or the rookery account), and print its link", runServerFirstAdmin},
		{"server migrate-identity", "[--remove-stack [--yes]] [--local]", "move the people of an earlier release's identity stack into the built-in issuer, keeping their subjects; with --remove-stack, remove the stopped stack", runServerMigrateIdentity},
		{"server move", "--to URL [--local]", "tell every connected host the server's new hub address, with the current one as fallback", runServerMove},
		{"server edge", "ADDRESS [--no-follow] [--local]", "set the edge address, where people and hosts reach the hub, and serve the edge there", runServerEdge},
		{"server remove-mesh", "[--force] [--no-follow] [--local]", "remove the mesh an earlier release set up, once every host has moved to the edge (or at once with --force)", runServerRemoveMesh},
		{"relay install", "[root@ADDRESS] [--address ADDRESS] [--link-port PORT] [--hub-port PORT]", "install a relay, here or over SSH, which carries a server's edge from its public address, and print its relay link", runRelayInstall},
		{"relay token", "[--dir DIR]", "print a new relay link with a fresh pairing token, on the relay's machine", runRelayToken},
		{"relay serve", "[--dir DIR]", "run the relay (the rookery-relay unit runs this)", runRelayServe},
		{"relay link", "[--hub-port PORT]", "keep the server's link to its relay up (the rookery-relay-link unit runs this)", runRelayLink},
		{"server auto-upgrade", "[on|off] [--local]", "whether the server upgrades itself to a newer release (off unless turned on)", runServerAutoUpgrade},
		{"server doctor", "", "check this server and say how to fix each problem", runServerDoctor},
		{"hub-config", "--config FILE", "write the sparrow hub's config from the server's hub section (the rookery-hub unit runs this before the hub)", runHubConfig},
		{"serve", "--config FILE", "run rookery serve, node rookery (the rookery-serve unit runs this)", runServe},
		{"update", "[--to VERSION] [--release-url URL]", "replace this program with the newest release, or the one named, checked against its SHA256SUMS", runUpdate},
		{"version", "[--json]", "print the version (also rookery --version); --json prints the release manifest", runVersion},
	}
}

// Run runs the command line and returns the exit code.
func Run(ctx context.Context, e *Env, args []string) int {
	if e.Stdout == nil {
		e.Stdout = os.Stdout
	}
	if e.Stderr == nil {
		e.Stderr = os.Stderr
	}
	if e.Stdin == nil {
		e.Stdin = os.Stdin
	}
	if len(args) == 2 && args[0] == "help" && args[1] == "--json" {
		if err := writeJSON(e.Stdout); err != nil {
			fmt.Fprintln(e.Stderr, "rookery:", err)
			return 1
		}
		return 0
	}
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		usage(e.Stdout)
		return 0
	}
	if args[0] == "--version" {
		args = []string{"version"}
	}
	if args[0] == "--local" && len(args) > 1 {
		e.local, args = true, args[1:]
	}
	cmds := commands()
	sort.SliceStable(cmds, func(i, j int) bool { return len(cmds[i].name) > len(cmds[j].name) })
	line := strings.Join(args, " ")
	for _, c := range cmds {
		if line == c.name || strings.HasPrefix(line, c.name+" ") {
			n := len(strings.Fields(c.name))
			err := c.run(ctx, e, args[n:])
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			var ec exitCode
			if errors.As(err, &ec) {
				return int(ec)
			}
			if err != nil {
				fmt.Fprintln(e.Stderr, "rookery:", err)
				var ue usageError
				if errors.As(err, &ue) {
					return 2
				}
				return 1
			}
			return 0
		}
	}
	fmt.Fprintf(e.Stderr, "rookery: unknown command %q; run `rookery help`\n", line)
	return 2
}

func usage(w io.Writer) {
	fmt.Fprintln(w, "rookery: development machines on a Sparrow hub")
	fmt.Fprintln(w)
	for _, c := range commands() {
		fmt.Fprintf(w, "  rookery %-15s %-40s %s\n", c.name, c.args, c.summary)
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Run `rookery COMMAND --help` for a command's flags.")
	fmt.Fprintln(w, "On the server, `rookery --local COMMAND` reaches rookery serve over its local socket (as root or the rookery account), not the hub.")
	fmt.Fprintln(w, "ROOKERY_CONFIG_DIR is the CLI's config folder, which keeps its sign-in, instead of the user's config directory.")
	fmt.Fprintln(w, "ROOKERY_SOCKET is rookeryd's socket, for box's commands.")
}

// usageError is a mistake on the command line.
type usageError struct{ error }

func usagef(f string, a ...any) error { return usageError{fmt.Errorf(f, a...)} }

// flags makes a flag set that prints its errors as usage errors.
func flags(e *Env, name string) *flag.FlagSet {
	fs := flag.NewFlagSet("rookery "+name, flag.ContinueOnError)
	fs.SetOutput(e.Stderr)
	if e.flagSet != nil {
		e.flagSet(fs)
	}
	return fs
}

func parse(fs *flag.FlagSet, args []string) error {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return usageError{err}
	}
	if fs.NArg() > 0 {
		return usagef("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	return nil
}

// loadClient reads the CLI's hub config.
func loadClient() (*config.Client, error) {
	c, _, err := config.LoadClient()
	return c, err
}
