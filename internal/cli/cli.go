package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/ojuny-project/nix-connect/internal/clipboard"
	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/pathutil"
	"github.com/ojuny-project/nix-connect/internal/remote"
	"github.com/ojuny-project/nix-connect/internal/tui"
)

const DefaultSocket = "/run/nix-connect/control.sock"

func Run(args []string) error {
	global := flag.NewFlagSet("nixconnect", flag.ContinueOnError)
	global.SetOutput(os.Stderr)
	global.Usage = func() {
		usage(os.Stderr)
	}
	socket := global.String("socket", DefaultSocket, "local control socket")
	if err := global.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	rest := global.Args()
	client := httpapi.NewLocal(*socket)
	if len(rest) == 0 {
		return tui.Run(client)
	}

	command := rest[0]
	arguments := rest[1:]
	ctx := context.Background()

	switch command {
	case "status":
		return printJSON(client.Status(ctx))
	case "devices":
		return printJSON(client.Devices(ctx))
	case "info":
		return info(ctx, client, arguments)
	case "ssh":
		return ssh(ctx, client, arguments)
	case "remote-in":
		return remoteIn(ctx, client, arguments)
	case "cast":
		return castCommand(ctx, client, arguments)
	case "remote":
		return remoteCommand(ctx, client, arguments)
	case "jobs":
		return listJobs(ctx, client, arguments)
	case "job":
		return job(ctx, client, arguments)
	case "confirm":
		return confirm(ctx, client, arguments)
	case "cancel":
		return cancel(ctx, client, arguments)
	case "branches":
		return branches(ctx, client, arguments)
	case "flake":
		return flake(ctx, client, arguments)
	case "register":
		return register(ctx, client, arguments)
	case "unregister":
		return unregister(ctx, client, arguments)
	case "deploy":
		return deploy(ctx, client, arguments, false)
	case "update":
		return deploy(ctx, client, arguments, true)
	case "publish":
		return publish(ctx, client, arguments)
	case "push":
		return push(ctx, client, arguments)
	case "build-iso":
		return buildISO(ctx, client, arguments)
	case "reset":
		return client.ResetRegistration(ctx)
	case "panic":
		return panicKeys(ctx, client)
	case "targets":
		return targetsCommand(ctx, client, arguments)
	case "managers":
		return managersCommand(ctx, client, arguments)
	case "pair":
		return pair(ctx, client, arguments)
	case "key":
		return key(ctx, client, arguments)
	case "help", "--help", "-h":
		usage(os.Stdout)
		return nil
	default:
		return fmt.Errorf("nixconnect: unknown command %q", command)
	}
}

func usage(w io.Writer) {
	fmt.Fprintln(w, `nixconnect [--socket PATH] <command>

Commands:
  status                          show daemon status
  devices                         list discovered devices
  info <device>                   show one device
  ssh [-c CMD] <device>           open a session, or run one command
  remote-in <device>              remote into an existing graphical session or TTY
  cast <device>                   cast this desktop to a managed receiver
  remote status <device>          show the active remote session
  remote stop <device>            stop the active remote session
  jobs [--json]                   list jobs
  job [--error] <job>             show a job, or only its error
  confirm <job>                   confirm a pending deployment
  cancel <job>                    cancel a job
  branches --flake URL            list the remote branches of a flake
  flake <device> [--json]         show the registered flake, local flake and comparison
  register <device> --flake URL   register a flake on a device
  unregister <device>             remove a device registration
  deploy <device> --flake URL     install or deploy a different flake
  update <device>                 update from the registered flake
  publish --remote URL            publish a no-commit device to a new remote
  push <device>                   push the local flake commits to its upstream
  reset                           reset the registration to no-commit
  targets [remove <device>]       list or forget targets
  managers [remove <fingerprint>] list or remove accepted manager keys
  build-iso [--source URL] [--output PATH]
                                  build a deploy target ISO out-link
  pair start <device>             start a one-way pairing as the manager
  pair pending                    list pending pairing requests
  pair confirm <device> <code>    confirm pairing on this device
  key list                        list the management keys held here
  key select <fingerprint>        choose the pairing and ISO key
  key rotate                      create and select a new management key
  key redeploy <device>...        install the selected key and drop the others
  key share                       start a key share and print the one-time secret
  key receive <device> <secret>   import a shared management key
  panic                           revoke all management privileges

A device is a hostname, a short id or a fingerprint.

With no command, nixconnect opens the TUI.`)
}

func info(ctx context.Context, client *httpapi.Client, args []string) error {
	if len(args) != 1 {
		return errors.New("nixconnect: info requires a device id")
	}
	devices, err := client.Devices(ctx)
	if err != nil {
		return err
	}
	for _, device := range devices {
		if device.ID == args[0] || device.ShortID == args[0] || strings.EqualFold(device.Hostname, args[0]) {
			return printJSON(device)
		}
	}
	return fmt.Errorf("nixconnect: unknown device %q", args[0])
}

func ssh(ctx context.Context, client *httpapi.Client, args []string) error {
	set := flag.NewFlagSet("ssh", flag.ContinueOnError)
	command := set.String("c", "", "run a command instead of an interactive session")
	if err := set.Parse(args); err != nil {
		return err
	}
	target := set.Args()
	if len(target) != 1 {
		return errors.New("nixconnect: ssh requires a device")
	}
	info, err := client.SSH(ctx, target[0])
	if err != nil {
		return err
	}
	path, err := exec.LookPath("ssh")
	if err != nil {
		return err
	}
	environment := make([]string, 0, len(os.Environ())+1)
	for _, entry := range os.Environ() {
		if strings.HasPrefix(entry, "SSH_AUTH_SOCK=") {
			continue
		}
		environment = append(environment, entry)
	}
	if info.AgentSocket != "" {
		environment = append(environment, "SSH_AUTH_SOCK="+info.AgentSocket)
	}
	sshArgs := []string{
		"ssh",
		"-o", "StrictHostKeyChecking=no",
		"-o", "UserKnownHostsFile=/dev/null",
		"-o", "LogLevel=ERROR",
		"-p", fmt.Sprint(info.Port),
		info.User + "@" + info.Host,
	}
	if *command != "" {
		sshArgs = append(sshArgs, *command)
	}
	return syscall.Exec(path, sshArgs, environment)
}

func listJobs(ctx context.Context, client *httpapi.Client, args []string) error {
	set := flag.NewFlagSet("jobs", flag.ContinueOnError)
	asJSON := set.Bool("json", false, "print raw job JSON")
	if err := set.Parse(args); err != nil {
		return err
	}
	list, err := client.Jobs(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(list)
	}
	writer := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(writer, "ID\tKIND\tSTATE\tTARGET\tUPDATED\tERROR BYTES")
	for _, job := range list {
		target := job.Target
		if job.Local {
			target = "local"
		} else if target == "" {
			target = "-"
		}
		updated := "-"
		if !job.Updated.IsZero() {
			updated = job.Updated.Local().Format("2006-01-02 15:04:05")
		}
		fmt.Fprintf(writer, "%s\t%s\t%s\t%s\t%s\t%d\n",
			job.ID, job.Kind, job.State, target, updated, len(job.Error))
	}
	return writer.Flush()
}

func job(ctx context.Context, client *httpapi.Client, args []string) error {
	onlyError := false
	positional := make([]string, 0, len(args))
	for _, argument := range args {
		switch argument {
		case "--error", "-error":
			onlyError = true
		default:
			positional = append(positional, argument)
		}
	}
	if len(positional) != 1 {
		return errors.New("nixconnect: job requires a job id")
	}
	job, err := client.Job(ctx, positional[0])
	if err != nil {
		return err
	}
	if onlyError {
		if job.Error == "" {
			fmt.Println("no error")
			return nil
		}
		message := httpapi.CleanError(job.Error)
		fmt.Print(message)
		if !strings.HasSuffix(message, "\n") {
			fmt.Println()
		}
		return nil
	}
	return printJSON(job)
}

// Message returns an error without internal package prefixes.
func Message(err error) string {
	if err == nil {
		return ""
	}
	return httpapi.CleanError(err.Error())
}

func confirm(ctx context.Context, client *httpapi.Client, args []string) error {
	if len(args) != 1 {
		return errors.New("nixconnect: confirm requires a job id")
	}
	return client.Confirm(ctx, args[0])
}

func cancel(ctx context.Context, client *httpapi.Client, args []string) error {
	if len(args) != 1 {
		return errors.New("nixconnect: cancel requires a job id")
	}
	return client.Cancel(ctx, args[0])
}

func branches(ctx context.Context, client *httpapi.Client, args []string) error {
	set := flag.NewFlagSet("branches", flag.ContinueOnError)
	repository := set.String("flake", "", "flake git URL")
	if err := set.Parse(args); err != nil {
		return err
	}
	url := strings.TrimSpace(*repository)
	if url == "" {
		return errors.New("nixconnect: branches requires --flake URL")
	}
	info, err := client.InspectFlake(ctx, httpapi.FlakeInspectRequest{Repository: url})
	if err != nil {
		return fmt.Errorf("nixconnect: cannot list branches: %w", err)
	}
	for _, branch := range info.Branches {
		fmt.Println(branch)
	}
	return nil
}

func flake(ctx context.Context, client *httpapi.Client, args []string) error {
	set := flag.NewFlagSet("flake", flag.ContinueOnError)
	asJSON := set.Bool("json", false, "print raw flake status JSON")
	id, err := parseDeviceCommand(set, args, "flake")
	if err != nil {
		return err
	}
	info, err := client.Target(ctx, id)
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(info.Flake)
	}
	status := info.Flake
	registered := fallbackText(status.RegisteredURL, "-")
	if status.RegisteredBranch != "" {
		registered += " " + status.RegisteredBranch
	}
	upstream := fallbackText(status.UpstreamURL, "-")
	if status.UpstreamBranch != "" {
		upstream += " " + status.UpstreamBranch
	}
	fmt.Println("registered:", registered)
	fmt.Println("local:", fallbackText(status.LocalPath, "-"))
	fmt.Println("upstream:", upstream)
	fmt.Println("compare:", status.ComparisonText())
	return nil
}

func register(ctx context.Context, client *httpapi.Client, args []string) error {
	set := flag.NewFlagSet("register", flag.ContinueOnError)
	repository := set.String("flake", "", "flake git URL")
	branch := set.String("branch", "main", "flake branch")
	host := set.String("host", "", "nixosConfigurations host")
	account := set.String("account", "", "login account on the target")
	sshUser := set.String("ssh-user", "", "SSH user")
	sshPort := set.Int("ssh-port", 0, "SSH port")
	password := set.String("password", "", "sudo password for the target account")
	passwordStdin := set.Bool("password-stdin", false, "read the sudo password from stdin")
	id, err := parseDeviceCommand(set, args, "register")
	if err != nil {
		return err
	}
	secret, err := passwordValue(*password, *passwordStdin)
	if err != nil {
		return err
	}
	selectedHost := strings.TrimSpace(*host)
	if selectedHost == "" && strings.TrimSpace(*repository) != "" {
		info, err := client.InspectFlake(ctx, httpapi.FlakeInspectRequest{Repository: *repository, Branch: *branch})
		if err != nil {
			return err
		}
		switch len(info.Hosts) {
		case 0:
			return errors.New("nixconnect: the flake exposes no nixosConfigurations hosts; pass --host")
		case 1:
			selectedHost = info.Hosts[0]
		default:
			return fmt.Errorf("nixconnect: the flake exposes multiple hosts (%s); pass --host", strings.Join(info.Hosts, ", "))
		}
	}
	return client.Register(ctx, id, httpapi.RegisterRequest{
		Repository: *repository,
		Branch:     *branch,
		Host:       selectedHost,
		Account:    *account,
		SSHUser:    *sshUser,
		SSHPort:    *sshPort,
		Password:   secret,
	})
}

func unregister(ctx context.Context, client *httpapi.Client, args []string) error {
	set := flag.NewFlagSet("unregister", flag.ContinueOnError)
	password := set.String("password", "", "sudo password for the target account")
	passwordStdin := set.Bool("password-stdin", false, "read the sudo password from stdin")
	id, err := parseDeviceCommand(set, args, "unregister")
	if err != nil {
		return err
	}
	secret, err := passwordValue(*password, *passwordStdin)
	if err != nil {
		return err
	}
	return client.Unregister(ctx, id, secret)
}

func deploy(ctx context.Context, client *httpapi.Client, args []string, update bool) error {
	set := flag.NewFlagSet("deploy", flag.ContinueOnError)
	repository := set.String("flake", "", "flake git URL")
	branch := set.String("branch", "main", "flake branch")
	targetRepository := set.String("target-repository", "", "origin URL for the installed clone")
	targetBranch := set.String("target-branch", "", "origin branch for the installed clone; empty copies the flake branch")
	clonePath := set.String("clone-path", "", "clone path inside the target home")
	host := set.String("host", "", "nixosConfigurations configuration")
	hostname := set.String("hostname", "", "hostname of the installed system; empty uses the configuration hostname for Ojuny or keeps the flake hostname")
	disk := set.String("disk", "", "target disk device for a live install")
	account := set.String("account", "", "target account for a live install")
	adminKey := set.String("admin-key", "", "management public key")
	firmware := set.String("firmware", "efi", "target firmware: efi or bios")
	user := set.String("user", "", "account to create on an Ojuny target")
	fullname := set.String("fullname", "", "display name for the Ojuny account")
	userPassword := set.String("user-password", "", "password for the Ojuny account")
	shell := set.String("shell", "", "login shell for the Ojuny account: zsh, bash or fish")
	timezone := set.String("timezone", "", "IANA timezone for an Ojuny target")
	locale := set.String("locale", "", "locale for an Ojuny target")
	keymap := set.String("keymap", "", "console keymap for an Ojuny target")
	fileSystem := set.String("filesystem", "", "root filesystem for an Ojuny target: ext4, btrfs, xfs or f2fs")
	swap := set.String("swap", "", "swap for an Ojuny target: none, small or suspend")
	espSize := set.String("esp-size", "", "ESP size for an Ojuny target")
	encrypt := set.Bool("encrypt", false, "encrypt the Ojuny root partition with LUKS2")
	diskPassphrase := set.String("disk-passphrase", "", "LUKS2 passphrase for an Ojuny target")
	homeMode := set.String("home-mode", "", "second-drive /home mode: none, reformat or existing")
	homeDisk := set.String("home-disk", "", "whole disk for a reformatted /home")
	homePartition := set.String("home-partition", "", "existing partition for /home")
	homeFileSystem := set.String("home-filesystem", "ext4", "filesystem for a reformatted /home: ext4, btrfs, xfs or f2fs")
	homeEncrypt := set.Bool("home-encrypt", false, "encrypt a reformatted /home with LUKS2; shares --disk-passphrase when --encrypt is set")
	homePassphrase := set.String("home-passphrase", "", "LUKS2 passphrase for an encrypted or existing LUKS /home; optional when it uses the root passphrase")
	password := set.String("password", "", "sudo password for the target account")
	passwordStdin := set.Bool("password-stdin", false, "read the sudo password from stdin")
	mode := set.String("mode", "", "magic rollback mode: automatic or manual")
	magicOn := set.Bool("magic-rollback", false, "force magic rollback on")
	noMagic := set.Bool("no-magic-rollback", false, "force magic rollback off")
	timeout := set.Int("timeout", 0, "confirmation timeout in seconds")
	id, err := parseDeviceCommand(set, args, "deploy")
	if err != nil {
		return err
	}
	secret, err := passwordValue(*password, *passwordStdin)
	if err != nil {
		return err
	}
	var magic *bool
	if *magicOn {
		value := true
		magic = &value
	}
	if *noMagic {
		value := false
		magic = &value
	}
	if update {
		job, err := client.Update(ctx, id, httpapi.UpdateRequest{
			Password:      secret,
			Mode:          *mode,
			MagicRollback: magic,
			Timeout:       *timeout,
		})
		if err != nil {
			return err
		}
		fmt.Println(job)
		return nil
	}
	job, err := client.Deploy(ctx, id, httpapi.DeployRequest{
		Repository:       *repository,
		Branch:           *branch,
		TargetRepository: *targetRepository,
		TargetBranch:     *targetBranch,
		ClonePath:        *clonePath,
		Host:             *host,
		Hostname:         *hostname,
		Disk:             *disk,
		Account:          *account,
		AdminKey:         *adminKey,
		Firmware:         *firmware,
		Password:         secret,
		Mode:             *mode,
		MagicRollback:    magic,
		Timeout:          *timeout,
		User:             *user,
		Fullname:         *fullname,
		UserPassword:     *userPassword,
		Shell:            *shell,
		Timezone:         *timezone,
		Locale:           *locale,
		Keymap:           *keymap,
		FileSystem:       *fileSystem,
		Swap:             *swap,
		ESPSize:          *espSize,
		Encrypt:          *encrypt,
		DiskPassphrase:   *diskPassphrase,
		HomeMode:         *homeMode,
		HomeDisk:         *homeDisk,
		HomePartition:    *homePartition,
		HomeFileSystem:   *homeFileSystem,
		HomeEncrypt:      *homeEncrypt,
		HomePassphrase:   *homePassphrase,
	})
	if err != nil {
		return err
	}
	fmt.Println(job)
	return nil
}

func publish(ctx context.Context, client *httpapi.Client, args []string) error {
	set := flag.NewFlagSet("publish", flag.ContinueOnError)
	remote := set.String("remote", "", "new empty git remote")
	branch := set.String("branch", "", "branch to push")
	password := set.String("password", "", "sudo password for the target account")
	passwordStdin := set.Bool("password-stdin", false, "read the sudo password from stdin")
	if err := set.Parse(args); err != nil {
		return err
	}
	secret, err := passwordValue(*password, *passwordStdin)
	if err != nil {
		return err
	}
	job, err := client.Publish(ctx, httpapi.PublishRequest{
		RemoteURL: *remote,
		Branch:    *branch,
		Password:  secret,
	})
	if err != nil {
		return err
	}
	fmt.Println(job)
	return nil
}

func push(ctx context.Context, client *httpapi.Client, args []string) error {
	set := flag.NewFlagSet("push", flag.ContinueOnError)
	password := set.String("password", "", "sudo password for the target account")
	passwordStdin := set.Bool("password-stdin", false, "read the sudo password from stdin")
	id, err := parseDeviceCommand(set, args, "push")
	if err != nil {
		return err
	}
	secret, err := passwordValue(*password, *passwordStdin)
	if err != nil {
		return err
	}
	job, err := client.Push(ctx, id, httpapi.PushRequest{Password: secret})
	if err != nil {
		return err
	}
	fmt.Println(job)
	return nil
}

func targetsCommand(ctx context.Context, client *httpapi.Client, args []string) error {
	if len(args) == 0 {
		targets, err := client.Targets(ctx)
		return printJSON(targets, err)
	}
	if len(args) == 2 && args[0] == "remove" {
		return client.RemoveTarget(ctx, args[1])
	}
	return errors.New("nixconnect: targets [remove <id>]")
}

func managersCommand(ctx context.Context, client *httpapi.Client, args []string) error {
	if len(args) == 0 {
		managers, err := client.Managers(ctx)
		return printJSON(managers, err)
	}
	if len(args) == 2 && args[0] == "remove" {
		return client.RemoveManager(ctx, args[1])
	}
	return errors.New("nixconnect: managers [remove <fingerprint>]")
}

func panicKeys(ctx context.Context, client *httpapi.Client) error {
	if err := client.Panic(ctx); err != nil {
		return err
	}
	fmt.Println("every manager key was removed; only this device's own keys remain")
	return nil
}

func buildISO(ctx context.Context, client *httpapi.Client, args []string) error {
	set := flag.NewFlagSet("build-iso", flag.ContinueOnError)
	output := "deploy-target-iso"
	set.StringVar(&output, "o", output, "output link path")
	set.StringVar(&output, "output", output, "output link path")
	source := set.String("source", "", "ISO template flake URL; stored on this device")
	if err := set.Parse(args); err != nil {
		return err
	}
	if set.NArg() != 0 {
		return errors.New("nixconnect: build-iso does not take positional arguments")
	}
	destination, err := pathutil.Expand(output)
	if err != nil {
		return err
	}
	if *source != "" {
		if err := client.SetISOSource(ctx, *source); err != nil {
			return err
		}
	}
	job, err := client.BuildISO(ctx, httpapi.ISORequest{Output: destination, Source: *source})
	if err != nil {
		return err
	}
	fmt.Println(job)
	fmt.Println(destination)
	return nil
}

func pair(ctx context.Context, client *httpapi.Client, args []string) error {
	if len(args) == 1 && args[0] == "pending" {
		pending, err := client.PairPending(ctx)
		if err != nil {
			return err
		}
		return printJSON(pending)
	}
	if len(args) < 2 {
		return errors.New("nixconnect: pair start <id>, pair pending or pair confirm <id> <code>")
	}
	switch args[0] {
	case "start":
		if len(args) != 2 {
			return errors.New("nixconnect: pair start <id>")
		}
		response, err := client.PairStart(ctx, httpapi.PairRequest{PeerID: args[1]})
		if err != nil {
			return err
		}
		if response.Paired {
			fmt.Println("managed", args[1])
			return nil
		}
		return printJSON(response)
	case "confirm":
		if len(args) != 3 {
			return errors.New("nixconnect: pair confirm <id> <code>")
		}
		return client.PairConfirm(ctx, httpapi.PairConfirmRequest{ID: args[1], Code: args[2]})
	default:
		return errors.New("nixconnect: pair start|pending|confirm")
	}
}

func key(ctx context.Context, client *httpapi.Client, args []string) error {
	if len(args) == 0 {
		return errors.New("nixconnect: key list|select|rotate|redeploy|share|receive")
	}
	switch args[0] {
	case "list":
		keys, err := client.Keys(ctx)
		return printJSON(keys, err)
	case "select":
		if len(args) != 2 {
			return errors.New("nixconnect: key select <fingerprint>")
		}
		return client.SelectKey(ctx, args[1])
	case "rotate":
		if len(args) != 1 {
			return errors.New("nixconnect: key rotate")
		}
		fingerprint, err := client.RotateKey(ctx)
		if err != nil {
			return err
		}
		fmt.Println(fingerprint)
		return nil
	case "redeploy":
		if len(args) < 2 {
			return errors.New("nixconnect: key redeploy <id>...")
		}
		return redeployKeys(ctx, client, args[1:])
	case "share":
		if len(args) != 1 {
			return errors.New("nixconnect: key share")
		}
		response, err := client.ShareStart(ctx)
		if err != nil {
			return err
		}
		host := ""
		if status, statusErr := client.Status(ctx); statusErr == nil {
			host = status.Hostname
		}
		if host == "" {
			host = "<this-host>"
		}
		fmt.Println("secret:", response.Secret)
		fmt.Println("code:", response.Code)
		fmt.Println("expires:", response.Expires.Local().Format("15:04:05"))
		fmt.Println("on the other device run: nixconnect key receive " + host + " " + response.Secret)
		fmt.Println("compare the code on both devices before agreeing")
		return nil
	case "receive":
		if len(args) != 3 {
			return errors.New("nixconnect: key receive <host> <secret>")
		}
		response, err := client.ReceiveKey(ctx, httpapi.KeyReceiveRequest{Address: args[1], Secret: args[2]})
		if err != nil {
			return err
		}
		fmt.Println("imported key:", response.PublicKey)
		fmt.Println("shared by:", fallbackText(response.Source, response.SourceID))
		fmt.Println("code:", response.Code)
		fmt.Println("compare this code with the sharing device before trusting the key")
		return nil
	default:
		return errors.New("nixconnect: key list|select|rotate|redeploy|share|receive")
	}
}

func redeployKeys(ctx context.Context, client *httpapi.Client, ids []string) error {
	var failures []string
	for _, id := range ids {
		if err := client.RedeployKeys(ctx, id, httpapi.RedeployRequest{}); err != nil {
			fmt.Printf("%s: %v\n", id, err)
			failures = append(failures, id)
			continue
		}
		fmt.Printf("%s: selected key installed, other manager keys removed\n", id)
	}
	if len(failures) > 0 {
		return fmt.Errorf("nixconnect: re-deploy failed for %s", strings.Join(failures, ", "))
	}
	return nil
}

func fallbackText(value, fallbackValue string) string {
	if value == "" {
		return fallbackValue
	}
	return value
}

func parseDeviceCommand(set *flag.FlagSet, args []string, command string) (string, error) {
	var flags []string
	var positional []string
	for index := 0; index < len(args); index++ {
		argument := args[index]
		if !strings.HasPrefix(argument, "-") {
			positional = append(positional, argument)
			continue
		}
		flags = append(flags, argument)
		name := strings.TrimLeft(argument, "-")
		if strings.Contains(name, "=") {
			continue
		}
		if flagTakesValue(set, name) {
			if index+1 >= len(args) {
				return "", fmt.Errorf("nixconnect: %s: missing value for %s", command, argument)
			}
			index++
			flags = append(flags, args[index])
		}
	}
	if err := set.Parse(flags); err != nil {
		return "", err
	}
	if len(positional) != 1 {
		return "", fmt.Errorf("nixconnect: %s requires a device id", command)
	}
	return positional[0], nil
}

func flagTakesValue(set *flag.FlagSet, name string) bool {
	flag := set.Lookup(name)
	if flag == nil {
		return false
	}
	if boolean, ok := flag.Value.(interface{ IsBoolFlag() bool }); ok && boolean.IsBoolFlag() {
		return false
	}
	return true
}

func passwordValue(value string, stdin bool) (string, error) {
	if !stdin {
		return value, nil
	}
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(data), "\r\n"), nil
}

func remoteIn(ctx context.Context, client *httpapi.Client, args []string) error {
	if len(args) != 1 {
		return errors.New("nixconnect: remote-in requires a device")
	}
	session, err := client.RemoteIn(ctx, args[0], remote.Request{})
	if err != nil {
		return err
	}
	if err := printJSON(session); err != nil {
		return err
	}
	return waitRemoteSession(ctx, client, args[0], true)
}

func castCommand(ctx context.Context, client *httpapi.Client, args []string) error {
	if len(args) != 1 {
		return errors.New("nixconnect: cast requires a receiver device")
	}
	session, err := client.Cast(ctx, args[0], remote.CastRequest{})
	if err != nil {
		return err
	}
	if err := printJSON(session); err != nil {
		return err
	}
	return waitRemoteSession(ctx, client, args[0], false)
}

func remoteCommand(ctx context.Context, client *httpapi.Client, args []string) error {
	if len(args) != 2 {
		return errors.New("nixconnect: remote status|stop <device>")
	}
	switch args[0] {
	case "status":
		session, err := client.RemoteStatus(ctx, args[1])
		if err != nil {
			return err
		}
		return printJSON(session)
	case "stop":
		return client.RemoteStop(ctx, args[1])
	default:
		return errors.New("nixconnect: remote status|stop <device>")
	}
}

func waitRemoteSession(ctx context.Context, client *httpapi.Client, device string, bridge bool) error {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var lastRemote, lastLocal string
	for {
		status, err := client.RemoteStatus(ctx, device)
		if err != nil {
			return err
		}
		if !status.Active() {
			if status.Error != "" {
				return errors.New(status.Error)
			}
			return nil
		}
		if bridge && status.State == remote.StateConnected {
			if remoteClip, err := client.LocalClipboardGet(ctx); err == nil && remoteClip.Text != "" && remoteClip.Text != lastRemote {
				if clipboard.Write(remoteClip.Text) == nil {
					lastRemote = remoteClip.Text
					lastLocal = remoteClip.Text
				}
			}
			if localClip, err := clipboard.Read(); err == nil && localClip != "" && localClip != lastLocal {
				if err := client.LocalClipboardSet(ctx, remote.Clipboard{Text: localClip}); err == nil {
					lastLocal = localClip
					lastRemote = localClip
				}
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func printJSON(value any, errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}
