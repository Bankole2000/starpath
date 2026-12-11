package app

import (
	"context"
	"net/http"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/Bankole2000/starpath/apps/pipeline/internal/dataset"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
	"github.com/Bankole2000/starpath/packages/core/store"
)

// annotationNoSettings marks commands that don't read the environment's settings.
const annotationNoSettings = "starpath.no-settings"

// downloadBackoff is the wait before the first download retry.
const downloadBackoff = 2 * time.Second

func (r *runner) dataCommands() *cobra.Command {
	data := &cobra.Command{Use: "data", Short: "Dataset versions", Args: cobra.NoArgs}

	var src dataset.Source
	var synthetic, ifAbsent bool
	imp := &cobra.Command{
		Use:   "import",
		Short: "Download, verify and record a dataset version (or --synthetic, offline)",
		Long: "Downloads the extract (resuming an interrupted download), verifies it against the published\n" +
			"SHA-256 or MD5 checksum, validates it as OSM PBF and records it as an immutable dataset version.\n" +
			"Defaults come from STARPATH_DATASET_SOURCE_URL, _CHECKSUM_URL, _REGION and _LICENCE.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return r.dataImport(cmd, src, synthetic, ifAbsent)
		},
	}
	imp.Flags().BoolVar(&synthetic, "synthetic", false, "import the bundled synthetic dataset, offline")
	imp.Flags().StringVar(&src.URL, "source-url", "", "URL of the .osm.pbf extract")
	imp.Flags().StringVar(&src.ChecksumURL, "checksum-url", "", "URL of its published SHA-256 or MD5 checksum")
	imp.Flags().StringVar(&src.Region, "region", "", "region name to record (default: the file name)")
	imp.Flags().StringVar(&src.Licence, "licence", "", "licence to record (default: "+dataset.DefaultLicence+")")
	imp.Flags().BoolVar(&ifAbsent, "if-absent", false, "print the existing version instead of failing when it was imported already")
	imp.MarkFlagsMutuallyExclusive("synthetic", "source-url")
	imp.MarkFlagsMutuallyExclusive("synthetic", "checksum-url")

	data.AddCommand(imp,
		&cobra.Command{
			Use:   "versions",
			Short: "List the dataset versions, newest first",
			Args:  cobra.NoArgs,
			RunE:  func(cmd *cobra.Command, _ []string) error { return r.dataVersions(cmd.Context()) },
		},
		&cobra.Command{
			Use:   "validate <version>",
			Short: "Check a stored dataset version against its checksum and read it again",
			Args:  cobra.ExactArgs(1),
			RunE:  func(cmd *cobra.Command, args []string) error { return r.dataValidate(cmd.Context(), args[0]) },
		},
		&cobra.Command{
			// Run by `data import` and `data validate` in a child process (dataset.Isolated).
			Use:         "inspect <file>",
			Short:       "Read a PBF file and print its counts and bounding box",
			Hidden:      true,
			Args:        cobra.ExactArgs(1),
			Annotations: map[string]string{annotationNoSettings: "true"},
			RunE: func(cmd *cobra.Command, args []string) error {
				st, err := dataset.Inspect(cmd.Context(), args[0])
				if err != nil {
					return err
				}
				return r.result(st)
			},
		},
	)
	return data
}

func (r *runner) importer(ctx context.Context) (*dataset.Importer, func(), error) {
	s := r.settings
	pool, err := store.Open(ctx, s.DatabaseURL, s.DatabasePassword)
	if err != nil {
		return nil, nil, err
	}
	inspect := r.env.Inspect
	if inspect == nil {
		exe, err := os.Executable()
		if err != nil {
			pool.Close()
			return nil, nil, errs.Wrap(gen.ErrInternal, err)
		}
		inspect = dataset.Isolated(exe, "data", "inspect")
	}
	limited := func(ctx context.Context, path string) (dataset.Stats, error) {
		ctx, cancel := context.WithTimeout(ctx, s.ValidateTimeout)
		defer cancel()
		return inspect(ctx, path)
	}
	return &dataset.Importer{
		Versions: &dataset.Versions{DB: pool},
		DataDir:  s.DataDir,
		Download: dataset.Downloader{
			Client:  &http.Client{Transport: http.DefaultTransport},
			Retries: s.DownloadRetries,
			Backoff: downloadBackoff,
			Log:     r.log,
		},
		DownloadTimeout: s.DownloadTimeout,
		Inspect:         limited,
		Log:             r.log,
	}, pool.Close, nil
}

func (r *runner) dataImport(cmd *cobra.Command, src dataset.Source, synthetic, ifAbsent bool) error {
	ctx := cmd.Context()
	s := r.settings
	if !synthetic {
		// Flags override the configured defaults.
		if src.URL == "" {
			src.URL = s.DatasetSourceURL
		}
		if src.ChecksumURL == "" && !cmd.Flags().Changed("source-url") {
			src.ChecksumURL = s.DatasetChecksumURL
		}
		if src.Region == "" {
			src.Region = s.DatasetRegion
		}
		if src.Licence == "" {
			src.Licence = s.DatasetLicence
		}
	}
	im, closeDB, err := r.importer(ctx)
	if err != nil {
		return err
	}
	defer closeDB()
	opts := dataset.Options{IfAbsent: ifAbsent}
	var dv gen.DatasetVersion
	if synthetic {
		dv, err = im.ImportSynthetic(ctx, opts)
	} else {
		dv, err = im.ImportURL(ctx, src, opts)
	}
	if err != nil {
		return err
	}
	return r.result(dv)
}

func (r *runner) dataVersions(ctx context.Context) error {
	im, closeDB, err := r.importer(ctx)
	if err != nil {
		return err
	}
	defer closeDB()
	list, err := im.Versions.List(ctx)
	if err != nil {
		return err
	}
	return r.result(gen.DatasetVersionList{Versions: list})
}

func (r *runner) dataValidate(ctx context.Context, id string) error {
	im, closeDB, err := r.importer(ctx)
	if err != nil {
		return err
	}
	defer closeDB()
	check, err := im.Check(ctx, id)
	if check.ID != "" {
		// The check is the one document; a failed check's error only sets the exit code.
		if werr := r.result(check); werr != nil {
			return werr
		}
	}
	return err
}
