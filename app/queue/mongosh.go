package queue

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"nexussds.com/jobrunr/app/config"
	"nexussds.com/jobrunr/app/sqlrun"
)

// ShellMongosh marks a job whose Command is a MongoDB Shell (mongosh) script.
// The stored MongoDB connection travels in Env; the script runs through the
// mongosh program (see ExecMongosh).
const ShellMongosh = "@mongosh"

// MongoshBin is the mongosh executable: JOBRUNR_MONGOSH_BIN, else "mongosh" on PATH.
func MongoshBin() string {
	if b := config.MongoshBin(); b != "" {
		return b
	}
	return "mongosh"
}

// ExecMongosh runs a script with mongosh against the MongoDB connection
// exported in env, streaming its stdout and stderr line by line. The script is
// handed over as a temporary .js file (removed afterwards) and the connection
// as a URI, which is built here and never stored in the job. The connection
// itself is not passed on to the process; parameters and globals are, so the
// script reads them from process.env.
func ExecMongosh(ctx context.Context, script string, env []string, emit func(string)) error {
	conn, ok := sqlrun.ConnFromEnv(env)
	if !ok {
		return errors.New("no database connection for this mongosh job")
	}
	if conn.Driver != sqlrun.DriverMongoDB {
		d, _ := sqlrun.NormalizeDriver(conn.Driver)
		return fmt.Errorf("mongosh tools can only use MongoDB connections (the connection uses %s)", d)
	}
	uri, tlsFlags, secrets, err := sqlrun.MongoshInvocation(conn)
	if err != nil {
		return err
	}
	bin := MongoshBin()
	path, err := exec.LookPath(bin)
	if err != nil {
		return fmt.Errorf("mongosh was not found (%q): install the MongoDB Shell, or set JOBRUNR_MONGOSH_BIN to its path", bin)
	}
	f, err := os.CreateTemp("", "jobrunr-mongosh-*.js") // 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.WriteString(script); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}

	args := append([]string{uri, "--quiet"}, tlsFlags...)
	args = append(args, "--file", f.Name())
	cmd := exec.CommandContext(ctx, path, args...)
	configureProcess(cmd)
	var jobEnv []string
	for _, kv := range env {
		if k, _, _ := strings.Cut(kv, "="); !sqlrun.MongoConnEnvKeys[k] {
			jobEnv = append(jobEnv, kv)
		}
	}
	cmd.Env = append(os.Environ(), jobEnv...)
	pr, pw := ioPipe()
	defer pr.Close()
	cmd.Stdout, cmd.Stderr = pw, pw // one pipe keeps the output in order
	if err := cmd.Start(); err != nil {
		pw.Close()
		return fmt.Errorf("cannot start mongosh: %s", sqlrun.Redact(err.Error(), secrets))
	}
	pw.Close() // the child holds its own copy; we only read
	scanLines(pr, func(line string) { emit(sqlrun.Redact(line, secrets)) })
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("mongosh failed: %s", sqlrun.Redact(err.Error(), secrets))
	}
	return nil
}
