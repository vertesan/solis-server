package makino

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/vertesan/solis-server/internal/db"
	"github.com/vertesan/solis-server/internal/db/store/opsolis"
	"github.com/vertesan/solis-server/internal/makino/masterdata"
	"github.com/vertesan/solis-server/internal/makino/usertransfer"
	"github.com/vertesan/solis-server/internal/server/http/admin"
)

func runUserTransfer(ctx context.Context, serverURL, command string, args []string, stdout, stderr io.Writer) (retErr error) {
	flags := flag.NewFlagSet("makino user "+command, flag.ContinueOnError)
	flags.SetOutput(stderr)
	file := flags.String("file", "", "input/output user YAML archive (required)")
	official := flags.Bool("official", false, "use a minimal official-account snapshot instead of a lossless Solis backup")
	id := flags.String("id", "", "public user ID (export selector or official import override)")
	suid := flags.String("suid", "", "server user UUID (export selector or official import override)")
	var force, dryRun bool
	var password string
	options := usertransfer.OfficialExportOptions{}
	if command == "export" {
		flags.BoolVar(&force, "force", false, "replace an existing regular output file")
		flags.StringVar(&options.CredentialFile, "credentials", "secrets/user.json", "official Firebase credential JSON file")
		flags.StringVar(&options.AppVersion, "app-version", "", "official app version; defaults to local server profile")
		flags.StringVar(&options.MasterVersion, "master-version", "", "official master version; defaults to original local baseline")
		flags.StringVar(&options.Platform, "platform", "", "official x-platform header; defaults to local server profile")
		flags.StringVar(&options.FirebaseAPIKey, "firebase-api-key", "", "official Firebase API key, needed to refresh expired credentials")
	} else {
		flags.BoolVar(&dryRun, "dry-run", false, "validate without importing user data")
		flags.StringVar(&password, "password", "", "new local transfer password for official import; generated if omitted")
	}
	flags.Usage = func() {
		fmt.Fprintf(stderr, "Usage: makino user %s --file PATH [options]\n", command)
		flags.PrintDefaults()
		fmt.Fprintln(stderr, "Use the server's resource directory. When Solis is running, transfers use its authenticated admin API.\nOfficial export makes only authentication, Home/Enter and User/Get requests; it may trigger automatic login/home effects.\nArchives must match --official. Existing accounts are never replaced. Official credentials are not exported.")
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected positional arguments")
	}
	if *file == "" || *file == "-" {
		return errors.New("--file is required; user archives cannot use stdin/stdout")
	}
	if command == "export" {
		if err := usertransfer.CheckExportPath(*file, force); err != nil {
			return err
		}
		if *official {
			if *id != "" || *suid != "" {
				return errors.New("official export selects the credential's account, not --id/--suid")
			}
			archivePath, err := filepath.Abs(*file)
			if err != nil {
				return err
			}
			credentialPath, err := filepath.Abs(options.CredentialFile)
			if err != nil {
				return err
			}
			if archivePath == credentialPath {
				return errors.New("export cannot overwrite its credential file")
			}
			if outputInfo, err := os.Stat(archivePath); err == nil {
				if credentialInfo, err := os.Stat(credentialPath); err == nil && os.SameFile(outputInfo, credentialInfo) {
					return errors.New("export cannot overwrite its credential file")
				}
			}
			if err := officialExportDefaults(ctx, &options); err != nil {
				return err
			}
			fmt.Fprintln(stderr, "Official export: optional token refresh, then Auth/Login, Home/Enter and User/Get; no automatic retries.")
			snapshot, err := usertransfer.ExportOfficial(ctx, options)
			if err != nil {
				return err
			}
			if err := usertransfer.WriteOfficialArchive(*file, force, snapshot); err != nil {
				return err
			}
			return json.NewEncoder(stdout).Encode(&usertransfer.ImportResult{PublicUserID: snapshot.UserPublic.PublicUserId, ServerUserID: snapshot.UserPublic.ServerUserId, Documents: 3, Warnings: []string{"Minimal official snapshot only: images, feature-specific histories and hidden server state are not included."}})
		}
		if (*id == "") == (*suid == "") {
			return errors.New("local export requires exactly one of --id or --suid")
		}
		onlyOfficial := false
		flags.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "credentials", "app-version", "master-version", "platform", "firebase-api-key":
				onlyOfficial = true
			}
		})
		if onlyOfficial {
			return errors.New("credential/version options require --official")
		}
	} else if !*official && (*id != "" || *suid != "" || password != "") {
		return errors.New("Solis archives restore their original identities and credentials; overrides require --official")
	}
	operation := usertransfer.Operation{
		Command: command, Official: *official, PublicUserID: *id, ServerUserID: *suid, Password: password, DryRun: dryRun,
	}
	owner, err := masterdata.AcquireOwnership()
	var result *usertransfer.ImportResult
	switch {
	case errors.Is(err, masterdata.ErrOwnershipBusy):
		result, err = onlineUserTransfer(ctx, serverURL, operation, *file, force)
	case err == nil:
		defer func() { retErr = errors.Join(retErr, owner.Close()) }()
		if err := db.Connect(); err != nil {
			return err
		}
		defer func() { retErr = errors.Join(retErr, db.Disconnect()) }()
		result, err = operation.Run(ctx, *file, force)
	}
	if err != nil {
		return err
	}
	if dryRun {
		fmt.Fprintln(stderr, "Validation complete; no user records imported.")
	}
	return json.NewEncoder(stdout).Encode(result)
}

func onlineUserTransfer(ctx context.Context, serverURL string, operation usertransfer.Operation, filename string, force bool) (*usertransfer.ImportResult, error) {
	id, staged, err := usertransfer.NewArchiveStage()
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(filepath.Dir(staged))
	if operation.Command == "import" {
		if err := usertransfer.CopyArchive(ctx, filename, staged, false); err != nil {
			return nil, err
		}
	}
	var reply bytes.Buffer
	deadline, _ := ctx.Deadline()
	req := admin.UserTransferRequest{StageID: id, Deadline: deadline, Operation: operation}
	if err := postAdmin(ctx, serverURL, "/admin/user/transfer", req, operation.Password, &reply); err != nil {
		return nil, fmt.Errorf("online user %s (transfer %s): %w", operation.Command, id, err)
	}
	var result usertransfer.ImportResult
	if err := json.Unmarshal(reply.Bytes(), &result); err != nil || result.PublicUserID == "" || result.ServerUserID == "" {
		return nil, errors.New("admin server returned an invalid transfer result")
	}
	if operation.Command == "export" {
		if err := usertransfer.CheckExportPhotoPath(result.PublicUserID, filename); err != nil {
			return nil, err
		}
		if err := usertransfer.CopyArchive(ctx, staged, filename, force); err != nil {
			return nil, err
		}
	}
	return &result, nil
}

func officialExportDefaults(ctx context.Context, options *usertransfer.OfficialExportOptions) (retErr error) {
	if options.AppVersion != "" && options.MasterVersion != "" && options.Platform != "" {
		return nil
	}
	if err := db.Connect(); err != nil {
		return fmt.Errorf("read official export defaults, or supply --app-version, --master-version and --platform explicitly: %w", err)
	}
	defer func() { retErr = errors.Join(retErr, db.Disconnect()) }()
	profile, err := opsolis.FindServerProfile(ctx)
	if err != nil {
		return err
	}
	if options.AppVersion == "" {
		options.AppVersion = profile.AppVersion
	}
	if options.MasterVersion == "" {
		options.MasterVersion = profile.MasterVersionOrig
		if options.MasterVersion == "" {
			return errors.New("no original master baseline; provide --master-version for the official server")
		}
	}
	if options.Platform == "" {
		options.Platform = profile.Platform
	}
	if options.FirebaseAPIKey == "" {
		options.FirebaseAPIKey = profile.FirebaseProductKey
	}
	return nil
}
