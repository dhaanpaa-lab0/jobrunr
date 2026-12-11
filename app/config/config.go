// Package config holds application settings, resolved by viper in this order
// (highest first): command-line flags, JOBRUNR_* environment variables, a .env
// file, a config file (jobrunr.yaml/.json/.toml), then built-in defaults.
package config

import (
	"errors"
	"io/fs"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
	"github.com/spf13/viper"
)

const (
	// DefaultBrand is the product name used when JOBRUNR_BRAND is not set.
	DefaultBrand = "Job Runner"
	maxBrandLen  = 60
	// DefaultPort is the listen port when JOBRUNR_PORT is not set.
	DefaultPort = "8089"
	// DefaultWorkers is how many queued jobs may run at once.
	DefaultWorkers = 4
	// DefaultRetentionDays is how long finished jobs are kept.
	DefaultRetentionDays = 30
	// EnvPrefix prefixes every environment variable (JOBRUNR_PORT, ...).
	EnvPrefix = "JOBRUNR"
)

// Setting keys (also the config file keys and, with dashes, the flag names).
const (
	KeyBrand         = "brand"
	KeyPort          = "port"
	KeyWorkers       = "workers"
	KeyRetentionDays = "retention_days"
	KeyPublicURL     = "public_url"
	// KeyDisableExternalEditor turns off launching local editors for scripts.
	KeyDisableExternalEditor = "disable_external_editor"
	// KeyMongoshBin is the MongoDB Shell executable used by mongosh tools.
	KeyMongoshBin = "mongosh_bin"
)

func init() {
	viper.SetEnvPrefix(EnvPrefix)
	viper.AutomaticEnv()
	viper.SetDefault(KeyBrand, DefaultBrand)
	viper.SetDefault(KeyPort, DefaultPort)
	viper.SetDefault(KeyWorkers, DefaultWorkers)
	viper.SetDefault(KeyRetentionDays, DefaultRetentionDays)
}

// ReadConfigFile loads a config file. An explicit path must exist; with an
// empty path jobrunr.{yaml,json,toml} is looked up in the working directory
// and is optional. It returns the file used, if any.
func ReadConfigFile(path string) (string, error) {
	if path != "" {
		viper.SetConfigFile(path)
	} else {
		viper.SetConfigName("jobrunr")
		viper.AddConfigPath(".")
	}
	if err := viper.ReadInConfig(); err != nil {
		var nf viper.ConfigFileNotFoundError
		if path == "" && errors.As(err, &nf) {
			return "", nil
		}
		return "", err
	}
	return viper.ConfigFileUsed(), nil
}

// LoadDotEnv loads variables from the .env file in the working directory, if
// there is one. Variables already set in the real environment always win, so
// a .env file only supplies defaults.
func LoadDotEnv() {
	const file = ".env"
	if err := godotenv.Load(file); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Printf("config: could not read %s: %v", file, err)
		}
		return
	}
	log.Printf("config: loaded %s", file)
}

// Brand is the product name shown in the page title, navbar and server name
// (JOBRUNR_BRAND / --brand, default "Job Runner").
func Brand() string { return brandFrom(viper.GetString(KeyBrand)) }

func brandFrom(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return DefaultBrand
	}
	if r := []rune(v); len(r) > maxBrandLen {
		v = string(r[:maxBrandLen])
	}
	return v
}

// Port is the TCP port to listen on (JOBRUNR_PORT / --port, default 8089).
func Port() string {
	if v := strings.TrimSpace(viper.GetString(KeyPort)); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n < 65536 {
			return v
		}
		log.Printf("config: invalid port %q, using %s", v, DefaultPort)
	}
	return DefaultPort
}

// Workers is how many jobs may run at once (JOBRUNR_WORKERS / --workers, default 4).
func Workers() int {
	n, err := strconv.Atoi(strings.TrimSpace(viper.GetString(KeyWorkers)))
	if err != nil || n < 1 {
		log.Printf("config: invalid workers %q, using %d", viper.GetString(KeyWorkers), DefaultWorkers)
		return DefaultWorkers
	}
	return n
}

// RetentionPeriod is how long finished jobs are kept; 0 keeps them forever
// (JOBRUNR_RETENTION_DAYS / --retention-days, default 30).
func RetentionPeriod() time.Duration {
	n, err := strconv.Atoi(strings.TrimSpace(viper.GetString(KeyRetentionDays)))
	if err != nil || n < 0 {
		log.Printf("config: invalid retention days %q, using %d", viper.GetString(KeyRetentionDays), DefaultRetentionDays)
		n = DefaultRetentionDays
	}
	return time.Duration(n) * 24 * time.Hour
}

// PublicURL is the externally visible base URL (JOBRUNR_PUBLIC_URL), e.g.
// https://jobs.example.com. It is used for the OIDC redirect URL, to decide
// whether cookies are Secure, and as an accepted origin behind a reverse proxy.
// Empty means "derive it from each request".
func PublicURL() string {
	return strings.TrimRight(strings.TrimSpace(viper.GetString(KeyPublicURL)), "/")
}

// DisableExternalEditor reports whether launching local editors for scripts is
// switched off (JOBRUNR_DISABLE_EXTERNAL_EDITOR / --disable-external-editor),
// even on localhost.
func DisableExternalEditor() bool { return viper.GetBool(KeyDisableExternalEditor) }

// MongoshBin is the MongoDB Shell executable for mongosh tools
// (JOBRUNR_MONGOSH_BIN / --mongosh-bin). Empty means look up "mongosh" on PATH.
func MongoshBin() string { return strings.TrimSpace(viper.GetString(KeyMongoshBin)) }
