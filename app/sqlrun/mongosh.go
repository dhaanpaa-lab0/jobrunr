package sqlrun

import (
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// MongoConnEnvKeys are the environment variables a MongoDB connection travels
// in. They are never passed on to a mongosh process.
var MongoConnEnvKeys = map[string]bool{
	"JOBRUNR_DB_DRIVER": true, "JOBRUNR_DB_SSLMODE": true,
	"MONGO_HOST": true, "MONGO_PORT": true, "MONGO_DATABASE": true,
	"MONGO_USER": true, "MONGO_PASSWORD": true, "MONGO_AUTHSOURCE": true,
}

// IsMongoURI reports whether a connection's host holds a whole MongoDB URI
// (mongodb:// or mongodb+srv://, e.g. an Atlas cluster) instead of a host name.
func IsMongoURI(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	return strings.HasPrefix(h, "mongodb://") || strings.HasPrefix(h, "mongodb+srv://")
}

// MongoshInvocation builds what mongosh needs to connect: the connection URI
// (with credentials, so it must never be logged), the TLS flags for the
// connection's SSL mode, and the secret strings to blank out of any output.
//
// A host that is a full URI (mongodb+srv:// for Atlas, a replica set list, ...)
// is used as it is; the connection's user, password, database and auth
// database only fill in what the URI leaves out.
func MongoshInvocation(c Conn) (uri string, tlsFlags []string, secrets []string, err error) {
	if c.Driver != DriverMongoDB {
		return "", nil, nil, errors.New("mongosh tools can only use MongoDB connections")
	}
	switch c.SSLMode {
	case "require":
		tlsFlags = []string{"--tls", "--tlsAllowInvalidCertificates"} // encrypted, certificate not checked
	case "verify-ca", "verify-full":
		tlsFlags = []string{"--tls"}
	}
	authSource := orDefault(c.AuthSource, "admin")
	userinfo := ""
	if c.User != "" {
		userinfo = url.UserPassword(c.User, c.Password).String()
	}

	var scheme, hosts, db, query string
	if IsMongoURI(c.Host) {
		raw := strings.TrimSpace(c.Host)
		scheme, raw, _ = strings.Cut(raw, "://")
		scheme = strings.ToLower(scheme)
		authority, rest, _ := strings.Cut(raw, "/")
		if at := strings.LastIndex(authority, "@"); at >= 0 {
			userinfo, authority = authority[:at], authority[at+1:] // credentials in the URI win
			if _, pw, ok := strings.Cut(userinfo, ":"); ok && pw != "" {
				secrets = append(secrets, pw)
				if dec, derr := url.PathUnescape(pw); derr == nil && dec != pw {
					secrets = append(secrets, dec)
				}
			}
		}
		hosts = authority
		db, query, _ = strings.Cut(rest, "?")
		if db == "" {
			db = url.PathEscape(c.Database)
		}
	} else {
		if c.Host == "" {
			return "", nil, nil, errors.New("the MongoDB connection has no host")
		}
		port := c.Port
		if port == 0 {
			port = defaultMongoPort
		}
		scheme, hosts = "mongodb", net.JoinHostPort(strings.Trim(c.Host, "[]"), strconv.Itoa(port))
		db = url.PathEscape(c.Database)
	}
	if userinfo != "" && !hasQueryKey(query, "authSource") {
		if query != "" {
			query += "&"
		}
		query += "authSource=" + url.QueryEscape(authSource)
	}
	uri = scheme + "://"
	if userinfo != "" {
		uri += userinfo + "@"
		secrets = append(secrets, userinfo)
	}
	uri += hosts + "/" + db
	if query != "" {
		uri += "?" + query
	}
	if c.Password != "" {
		secrets = append(secrets, c.Password)
	}
	return uri, tlsFlags, secrets, nil
}

func hasQueryKey(query, key string) bool {
	for p := range strings.SplitSeq(query, "&") {
		if k, _, _ := strings.Cut(p, "="); strings.EqualFold(k, key) {
			return true
		}
	}
	return false
}

// Redact blanks the secrets out of a line of output. Short secrets are only
// removed as part of the "user:password" text, so a one-letter password cannot
// garble every line.
func Redact(line string, secrets []string) string {
	for _, s := range secrets {
		if len(s) >= 4 || strings.Contains(s, ":") {
			line = strings.ReplaceAll(line, s, "***")
		}
	}
	return line
}
