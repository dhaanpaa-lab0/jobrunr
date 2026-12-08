package sqlrun

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

const defaultMongoPort = 27017

// mongoEnv exports a MongoDB connection using MONGO_* variable names.
func (c Conn) mongoEnv() []string {
	env := []string{
		"JOBRUNR_DB_DRIVER=" + DriverMongoDB,
		"MONGO_HOST=" + c.Host,
		"MONGO_DATABASE=" + c.Database,
		"MONGO_USER=" + c.User,
		"MONGO_PASSWORD=" + c.Password,
		"MONGO_AUTHSOURCE=" + c.AuthSource,
	}
	if c.Port > 0 {
		env = append(env, fmt.Sprintf("MONGO_PORT=%d", c.Port))
	}
	if c.SSLMode != "" {
		env = append(env, "JOBRUNR_DB_SSLMODE="+c.SSLMode)
	}
	return env
}

func mongoFromEnv(env []string) (Conn, bool) {
	c := Conn{Driver: DriverMongoDB}
	found := false
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		switch k {
		case "MONGO_HOST":
			c.Host, found = v, true
		case "MONGO_PORT":
			fmt.Sscanf(v, "%d", &c.Port)
		case "MONGO_DATABASE":
			c.Database = v
		case "MONGO_USER":
			c.User = v
		case "MONGO_PASSWORD":
			c.Password = v
		case "MONGO_AUTHSOURCE":
			c.AuthSource = v
		case "JOBRUNR_DB_SSLMODE":
			c.SSLMode = v
		}
	}
	return c, found
}

func (c Conn) mongoOptions() *options.ClientOptions {
	port := c.Port
	if port == 0 {
		port = defaultMongoPort
	}
	host := orDefault(c.Host, "localhost")
	opts := options.Client().
		SetHosts([]string{fmt.Sprintf("%s:%d", host, port)}).
		SetServerSelectionTimeout(15 * time.Second).
		SetConnectTimeout(15 * time.Second).
		SetAppName("jobrunr")
	if c.User != "" {
		opts.SetAuth(options.Credential{
			Username:   c.User,
			Password:   c.Password,
			AuthSource: orDefault(c.AuthSource, "admin"),
		})
	}
	switch c.SSLMode {
	case "require":
		opts.SetTLSConfig(&tls.Config{InsecureSkipVerify: true}) // encrypted, certificate not checked
	case "verify-ca", "verify-full":
		opts.SetTLSConfig(&tls.Config{})
	}
	return opts
}

func describeMongo(c Conn) string {
	port := c.Port
	if port == 0 {
		port = defaultMongoPort
	}
	return fmt.Sprintf("%s:%d/%s", orDefault(c.Host, "localhost"), port, c.Database)
}

// mongoScript is the JSON a MongoDB tool holds in its script editor.
type mongoScript struct {
	Database   string   `bson:"database"`   // optional; defaults to the connection's database
	Collection string   `bson:"collection"` // required
	Pipeline   []bson.D `bson:"pipeline"`   // aggregation stages, MongoDB extended JSON
}

// ParseMongoScript reads {"collection": "...", "pipeline": [ {...}, ... ]}
// (optionally with "database"). Values use MongoDB extended JSON, so
// {"$oid": "..."} and {"$date": "..."} work. A bare pipeline array is
// rejected with a hint, since it has no collection to run against.
func ParseMongoScript(text string) (mongoScript, error) {
	var s mongoScript
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "[") {
		return s, errors.New(`a MongoDB script is an object: {"collection": "name", "pipeline": [ ... ]}`)
	}
	if err := bson.UnmarshalExtJSON([]byte(text), false, &s); err != nil {
		return s, fmt.Errorf("invalid MongoDB script JSON: %w", err)
	}
	if strings.TrimSpace(s.Collection) == "" {
		return s, errors.New(`MongoDB script needs a "collection"`)
	}
	if len(s.Pipeline) == 0 {
		return s, errors.New(`MongoDB script needs a non-empty "pipeline" array`)
	}
	return s, nil
}

// runMongoDB runs the aggregation pipeline and prints the documents as a table
// whose columns are the top-level fields (nested values print as JSON).
func runMongoDB(ctx context.Context, c Conn, script string, emit func(string)) error {
	s, err := ParseMongoScript(script)
	if err != nil {
		return err
	}
	dbName := orDefault(s.Database, c.Database)
	if dbName == "" {
		return errors.New("no database: set one on the connection or as \"database\" in the script")
	}
	client, err := mongo.Connect(c.mongoOptions())
	if err != nil {
		return fmt.Errorf("invalid connection: %w", err)
	}
	defer client.Disconnect(context.Background())

	cur, err := client.Database(dbName).Collection(s.Collection).Aggregate(ctx, s.Pipeline)
	if err != nil {
		return mongoError(c, err)
	}
	defer cur.Close(context.Background())

	var cols []string
	index := map[string]int{}
	var docs []map[string]*string
	total := 0
	for cur.Next(ctx) {
		var d bson.D
		if err := cur.Decode(&d); err != nil {
			return err
		}
		total++
		if total > MaxRows && !csvEnabled(ctx) {
			continue // CSV needs every document (the column set can grow)
		}
		row := make(map[string]*string, len(d))
		for _, e := range d {
			if _, ok := index[e.Key]; !ok {
				index[e.Key] = len(cols)
				cols = append(cols, e.Key)
			}
			row[e.Key] = mongoValue(e.Value)
		}
		docs = append(docs, row)
	}
	if err := cur.Err(); err != nil {
		return mongoError(c, err)
	}
	if total == 0 {
		emit("OK, 0 documents")
		return nil
	}
	rows := make([][]*string, len(docs))
	for i, d := range docs {
		rows[i] = make([]*string, len(cols))
		for j, name := range cols {
			rows[i][j] = d[name]
		}
	}
	for _, l := range Table(cols, rows, total) {
		emit(l)
	}
	if csvEnabled(ctx) {
		csvBegin(ctx, cols)
		for _, r := range rows {
			csvRow(ctx, r)
		}
		return csvEnd(ctx, emit)
	}
	return nil
}

func mongoError(c Conn, err error) error {
	if cmdErr, ok := errors.AsType[mongo.CommandError](err); ok {
		return fmt.Errorf("MongoDB error %d (%s): %s", cmdErr.Code, cmdErr.Name, cmdErr.Message)
	}
	if strings.Contains(err.Error(), "server selection") {
		return fmt.Errorf("cannot connect to %s: %w", describeMongo(c), err)
	}
	return err
}

// mongoValue renders one field for a table cell; nil means NULL.
func mongoValue(v any) *string {
	var s string
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		s = x
	case bson.ObjectID:
		s = x.Hex()
	case bson.DateTime:
		s = x.Time().UTC().Format(time.RFC3339Nano)
	default:
		out, err := bson.MarshalExtJSON(bson.D{{Key: "v", Value: v}}, false, false)
		if err != nil {
			s = fmt.Sprint(v)
		} else {
			var wrap struct {
				V json.RawMessage `json:"v"`
			}
			if json.Unmarshal(out, &wrap) == nil {
				s = string(wrap.V)
			} else {
				s = string(out)
			}
		}
	}
	return &s
}
