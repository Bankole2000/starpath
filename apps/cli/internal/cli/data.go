package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/Bankole2000/starpath/apps/cli/internal/compose"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

// The data commands run the pipeline's commands of the same name (docs/ROADMAP.md, M1 wave
// contract) and relay their JSON document: unchanged with --json, as a summary otherwise.

func newDataCmd(app *App) *cobra.Command {
	data := &cobra.Command{
		Use:   "data",
		Short: "Import and inspect dataset versions",
		Long: "Import OSM extracts as immutable dataset versions, list them and check them again.\n" +
			"Each command runs the pipeline with `docker compose run --rm pipeline`; start the deployment\n" +
			"with `starpath up` first.",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	data.AddCommand(newDataImportCmd(app), newDataVersionsCmd(app), newDataValidateCmd(app))
	return data
}

type importFlags struct {
	synthetic                               bool
	sourceURL, checksumURL, region, licence string
	ifAbsent                                bool
}

func newDataImportCmd(app *App) *cobra.Command {
	var f importFlags
	cmd := &cobra.Command{
		Use:   "import",
		Short: "Download, verify and validate an OSM extract and record it as a dataset version",
		Long: "Download the OSM extract (resuming an interrupted download), verify it against its published\n" +
			"SHA-256 or MD5 checksum, validate it and record it as an immutable dataset version.\n" +
			"Without flags it imports the dataset configured in starpath.yaml (dataset.sourceUrl,\n" +
			"checksumUrl, region, licence); flags override the configuration. --synthetic imports the\n" +
			"bundled synthetic town offline. Importing a file that is already imported fails with\n" +
			"DATASET_ALREADY_IMPORTED, or prints the existing version with --if-absent.",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := rejectDryRun(app, "data import"); err != nil {
				return err
			}
			if f.synthetic && (f.sourceURL != "" || f.checksumURL != "" || f.region != "" || f.licence != "") {
				return errs.New(gen.ErrUsageInvalid,
					errs.WithMessage("--synthetic can't be combined with --source-url, --checksum-url, --region or --licence."))
			}
			return app.dataImport(cmd.Context(), f)
		},
	}
	fl := cmd.Flags()
	fl.BoolVar(&f.synthetic, "synthetic", false, "import the bundled synthetic dataset, offline")
	fl.StringVar(&f.sourceURL, "source-url", "", "URL of the .osm.pbf extract (default: dataset.sourceUrl)")
	fl.StringVar(&f.checksumURL, "checksum-url", "", "URL of its published SHA-256 or MD5 checksum (default: dataset.checksumUrl)")
	fl.StringVar(&f.region, "region", "", "region name to record (default: dataset.region, else the file name)")
	fl.StringVar(&f.licence, "licence", "", "licence to record (default: dataset.licence, else ODbL-1.0)")
	fl.BoolVar(&f.ifAbsent, "if-absent", false, "print the existing version instead of failing when it was imported already")
	return cmd
}

// importArgs is the pipeline command line: flags first, then the deployment's configuration.
func importArgs(f importFlags, ds *gen.ConfigDataset) []string {
	args := []string{"data", "import"}
	if f.ifAbsent {
		args = append(args, "--if-absent")
	}
	if f.synthetic {
		return append(args, "--synthetic")
	}
	if ds == nil {
		ds = &gen.ConfigDataset{}
	}
	pick := func(flag string, cfg *string) string {
		if flag != "" || cfg == nil {
			return flag
		}
		return *cfg
	}
	src := pick(f.sourceURL, ds.SourceURL)
	sum := f.checksumURL
	if sum == "" && f.sourceURL == "" {
		// A configured checksum belongs to the configured source, not to one given here.
		sum = pick("", ds.ChecksumURL)
	}
	region := pick(f.region, ds.Region)
	licence := f.licence
	if licence == "" {
		licence = ds.Licence
	}
	for _, kv := range [][2]string{{"--source-url", src}, {"--checksum-url", sum}, {"--region", region}, {"--licence", licence}} {
		if kv[1] != "" {
			args = append(args, kv[0], kv[1])
		}
	}
	return args
}

func (a *App) dataImport(ctx context.Context, f importFlags) error {
	d, err := a.loadDeployment()
	if err != nil {
		return err
	}
	args := importArgs(f, d.config.Dataset)
	if f.synthetic {
		a.Out.Infof("Importing the synthetic dataset…")
	} else {
		a.Out.Infof("Importing a dataset: download, verify the checksum, validate…")
	}
	var dv gen.DatasetVersion
	raw, err := a.runPipelineJob(ctx, d, &dv, args...)
	if err != nil {
		return err
	}
	return a.Out.Result(raw, func(w io.Writer) error { return writeDatasetVersion(w, dv) })
}

func newDataVersionsCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "versions",
		Short: "List the imported dataset versions, newest first",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			d, err := app.loadDeployment()
			if err != nil {
				return err
			}
			var list gen.DatasetVersionList
			raw, err := app.runPipelineJob(cmd.Context(), d, &list, "data", "versions")
			if err != nil {
				return err
			}
			return app.Out.Result(raw, func(w io.Writer) error { return writeVersionList(w, list) })
		},
	}
}

func newDataValidateCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "validate <version>",
		Short: "Check a stored dataset version against its checksum and read it again",
		Long: "Check that the stored file of a dataset version still has the SHA-256 recorded at import,\n" +
			"then read it again as a PBF file. Exits 1 with DATASET_CHECKSUM_MISMATCH when the file\n" +
			"changed, DATASET_INVALID when it no longer reads, and DATASET_NOT_FOUND for an unknown version.",
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 {
				return errs.New(gen.ErrUsageInvalid,
					errs.WithMessage("`starpath data validate` takes one dataset version ID."),
					errs.WithHint("List them with `starpath data versions`."))
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			return app.dataValidate(cmd.Context(), args[0])
		},
	}
}

func (a *App) dataValidate(ctx context.Context, id string) error {
	d, err := a.loadDeployment()
	if err != nil {
		return err
	}
	a.Out.Infof("Checking dataset version %s…", id)
	job, err := d.project.RunPipeline(ctx, a.jobOptions(), "data", "validate", id)
	if err != nil {
		return err
	}
	// A failed check prints the check as its document (and exits 1); any other failure an
	// error body.
	var check gen.DatasetCheck
	if derr := decodeStrict(job.Stdout, &check); derr != nil || check.ID == "" {
		if job.ExitCode != 0 {
			return pipelineError(job)
		}
		return unexpectedOutput("data validate", derr)
	}
	if err := a.Out.Result(json.RawMessage(job.Stdout), func(w io.Writer) error { return writeCheck(a.Out, w, check) }); err != nil {
		return err
	}
	if job.ExitCode == 0 && check.Ok {
		return nil
	}
	return checkError(check)
}

// checkError is the error of a failed check: its first problem's code, when it is one.
func checkError(check gen.DatasetCheck) error {
	code, msg := gen.ErrDatasetInvalid, fmt.Sprintf("Dataset version %s failed its check.", check.ID)
	if ps := check.Validation.Problems; len(ps) > 0 {
		if _, known := gen.Errors[gen.ErrorCode(ps[0].Code)]; known {
			code = gen.ErrorCode(ps[0].Code)
		}
		msg = fmt.Sprintf("Dataset version %s failed its check: %s.", check.ID, ps[0].Message)
	}
	hint := "Restore the file from a backup or import the dataset again."
	return errs.New(code, errs.WithMessage("%s", msg), errs.WithHint(hint), errs.WithDetail("id", check.ID))
}

// runPipelineJob runs a pipeline command, decodes its document into v (with the generated
// contract type) and returns the document as printed, or the pipeline's error.
func (a *App) runPipelineJob(ctx context.Context, d *deployment, v any, args ...string) (json.RawMessage, error) {
	job, err := d.project.RunPipeline(ctx, a.jobOptions(), args...)
	if err != nil {
		return nil, err
	}
	if job.ExitCode != 0 {
		return nil, pipelineError(job)
	}
	if err := decodeStrict(job.Stdout, v); err != nil {
		return nil, unexpectedOutput(strings.Join(args, " "), err)
	}
	return json.RawMessage(bytes.TrimSpace(job.Stdout)), nil
}

func (a *App) jobOptions() compose.JobOptions {
	return compose.JobOptions{RequestID: newRequestID(), Logs: &progressWriter{out: a.Out}}
}

func decodeStrict(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func unexpectedOutput(command string, err error) error {
	return errs.New(gen.ErrInternal,
		errs.WithMessage("`pipeline %s` printed a document this CLI doesn't understand: %v.", command, err),
		errs.WithHint("Use the pipeline image of the same Starpath version as this CLI (`starpath version`)."))
}

// progressWriter shows the pipeline's info and warning log lines on stderr as progress;
// errors are left to the command's own error message.
type progressWriter struct{ out *Output }

func (p *progressWriter) Write(b []byte) (int, error) {
	var line struct {
		Level string `json:"level"`
		Msg   string `json:"msg"`
	}
	if json.Unmarshal(b, &line) != nil || line.Msg == "" {
		return len(b), nil
	}
	p.out.Debugf("%s", strings.TrimSpace(string(b)))
	switch line.Level {
	case "INFO":
		p.out.Infof("  %s", line.Msg)
	case "WARN":
		p.out.Warnf("%s", line.Msg)
	}
	return len(b), nil
}

// ---------- human output ----------

func writeDatasetVersion(w io.Writer, dv gen.DatasetVersion) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintf(tw, "Dataset version %s\n", dv.ID)
	rows := [][2]string{
		{"Region", dv.Region},
		{"Source", dv.SourceURL},
		{"Licence", dv.Licence},
		{"Size", humanBytes(dv.SizeBytes)},
		{"Contents", contents(dv.Validation)},
		{"Bounding box", bbox(dv.Bbox)},
		{"SHA-256", dv.Sha256},
		{"Imported", dv.ImportedAt.UTC().Format("2006-01-02 15:04:05Z")},
	}
	for _, r := range rows {
		_, _ = fmt.Fprintf(tw, "  %s\t%s\n", r[0], r[1])
	}
	return tw.Flush()
}

func writeVersionList(w io.Writer, list gen.DatasetVersionList) error {
	if len(list.Versions) == 0 {
		_, err := fmt.Fprintln(w, "No dataset versions yet. Import one with `starpath data import`.")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "ID\tREGION\tIMPORTED\tSIZE\tCONTENTS")
	for _, dv := range list.Versions {
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", dv.ID, dv.Region,
			dv.ImportedAt.UTC().Format("2006-01-02 15:04Z"), humanBytes(dv.SizeBytes), contents(dv.Validation))
	}
	return tw.Flush()
}

func writeCheck(o *Output, w io.Writer, c gen.DatasetCheck) error {
	if c.Ok {
		_, err := fmt.Fprintf(w, "Dataset version %s: %s (%s, %s)\n", c.ID, o.Paint(StateOK, "ok"),
			humanBytes(c.SizeBytes), contents(c.Validation))
		return err
	}
	_, _ = fmt.Fprintf(w, "Dataset version %s: %s\n", c.ID, o.Paint(StateFailed, "failed"))
	for _, p := range c.Validation.Problems {
		_, _ = fmt.Fprintf(w, "  %s: %s\n", p.Code, p.Message)
	}
	return nil
}

func contents(v gen.DatasetValidation) string {
	return fmt.Sprintf("%d nodes, %d ways, %d relations", v.Nodes, v.Ways, v.Relations)
}

func bbox(b []float64) string {
	if len(b) != 4 {
		return "none"
	}
	return fmt.Sprintf("%g, %g to %g, %g (lon, lat)", b[0], b[1], b[2], b[3])
}

func humanBytes(n int) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := unit, 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
