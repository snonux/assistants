package workspace

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func put(t *testing.T, dir, name, text string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func callPath(t *testing.T, w *Workspace, tool string, a Args) string {
	t.Helper()
	raw, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	return w.Call(t.Context(), tool, raw)
}

// Lines that name a credential without holding one.
var harmless = []struct{ file, text string }{
	{"login.ts", "  password: string;"},
	{"login.ts", "  password: string | undefined,"},
	{"login.ts", "  apiKey = process.env.API_KEY;"},
	{"login.ts", "  secret: `${prefix.secret}`,"},
	{"login.py", "password = getpass.getpass()"},
	{"login.py", `password = getpass.getpass("Password: ")`},
	{"login.py", `api_key = os.environ["SERVICE_API_KEY"]`},
	{"login.py", `api_key = os.getenv("SERVICE_API_KEY", default_key())`},
	{"login.py", `access_token = parser.get(section, "access_token")`},
	{"login.go", `	password, err := client.Get(ctx, "service-password")`},
	{"login.go", `	password := prompt(terminal, "Enter the password")`},
	{"login.go", `	secret := vault.Read(context.Background(), "service_secret")`},
	{"login.ts", "  password: options.password, // as typed\n  name: \"administrator\","},
	{"login.ts", "  password: options.password // as typed\n};\nconst title = \"something\";"},
	{"login.py", "password = load()  # from the \"keyring\"\nname = \"something\""},
	{"login.py", `self.password == getattr(other, "password", None)`},
	{"login.go", "	Password string `json:\"password\"`"},
	{"login.go", "	password: options.Password,"},
	{"conf.yaml", "client_secret: ${CLIENT_SECRET}"},
	{"conf.yaml", `client_secret: "${CLIENT_SECRET:?must be set}"`},
	{"conf.yaml", "password: {{ .Values.database.password }}"},
	{"conf.yaml", "  api_key: ${{ secrets.SERVICE_API_KEY }}"},
	{"setup.sh", "export DB_PASSWORD=$(pass show database)"},
	{"setup.sh", "export DB_PASSWORD=$OTHER_PASSWORD"},
	{"main.tf", "  password = var.database_password"},
	{"notes.md", "password: string;"},
	{"notes.md", "api_key: <your-api-key>"},
	{"schema.yaml", "password:\n  description: What the user types"},
	{"main.tf", `  password = file("secret.txt")`},
	{"main.go", `	password := os.Getenv("SERVICE_PASSWORD")`},
	{"main.go", `	secret := []byte(os.Getenv("SERVICE_SECRET"))`},
	{"token.go", `	token := os.Getenv("SERVICE_TOKEN")`},
	{"token.go", `	if token == "expired" || token != "missing" {`},
	{"credentials.py", `token = os.environ["SERVICE_TOKEN"]`},
	{"main.ts", `  password: form.password, username: "administrator",`},
	{"main.ts", `  const password = input("Enter the password");`},
	{"main.ts", "  password: {\n    type: \"string\","},
	{"main.py", `password = data.get("password") or data.get("api_key")`},
	{"main.tf", `  password = var.password # set in "production"`},
	{"token.go", `	token := strings.TrimPrefix(header, "Bearer ")`},
	{"token.go", `	return fmt.Errorf("token: %w", err)`},
	{"token.go", "	case token:\n		return \"something\", nil"},
	{"a.ts", "  apiKey:\n    process.env.SERVICE_API_KEY || loadKey(),"},
	{"a.py", "password = os.environ.get(\n    \"SERVICE_PASSWORD\",\n)"},
	{"a.py", "password = load()\nname = \"something\""},
	{"a.ts", "const a = `one`;\nconst b = {\n  password: options.password,\n  c: `two`,\n};"},
	{"a.go", "// `quoted`\n	password: options.Password,"},
	{"a.ts", "const env = `\nDB_PASSWORD=${password}\n`;"},
	{"a.yaml", "password:\n  description: The database\n  type: string\nvalue: something"},
	{"a.sh", `DB_PASSWORD=$(echo "$OTHER" | base64)`},
}

// Lines that hold a value, in the same kinds of file.
var secretLines = []struct{ file, text string }{
	{"login.ts", `  password: "hunter2hunter",`},
	{"login.ts", `  password: string = "hunter2hunter";`},
	{"login.ts", `  apiKey = process.env.API_KEY || "hunter2hunter";`},
	{"login.py", `password = 'hunter2hunter'`},
	{"login.py", `api_key = os.environ.get("SERVICE_API_KEY", "hunter2hunter")`},
	{"login.go", "	password: `hunter2hunter`,"},
	{"conf.yaml", "client_secret: hunter2hunter"},
	{"conf.yaml", `client_secret: "hunter2hunter"`},
	{"conf.yaml", "client_secret: ${CLIENT_SECRET:-hunter2hunter}"},
	{"conf.yaml", "client_secret: ${PREFIX}hunter2hunter"},
	{"settings.ini", "password=hunter2hunter"},
	{"login.py", `api_key = os.getenv("SERVICE_API_KEY", "hunter2hunter")`},
	{"settings.ini", "password=$uperS3cret"},
	{"settings.ini", "password=$2b$10$N9qo8uLOickgx2ZMRZoMye"},
	{"setup.sh", "export DB_PASSWORD=hunter2hunter"},
	{"main.py", "x = 'AKIAABCDEFGHIJKLMNOP'"},
	{"main.py", "x = 'ghp_abcdefghijklmnopqrstuvwxyz'"},
	// A source file named after credentials is no longer refused by its
	// name, so its text is held to a stricter rule.
	{"credentials.ts", `export const dbPassword = "hunter2hunter";`},
	{"secrets.py", `CONFIG = {"password": "hunter2hunter"}`},
	{"token.go", `const accessToken string = "hunter2hunter"`},
	{"token.go", `	token := "hunter2hunter"`},
	{"secrets.php", `return ['token' => 'hunter2hunter'];`},
	// Generated passwords contain what looks like a call or a variable.
	{"settings.ini", "password=Xk9(mQ2)vL"},
	{"settings.ini", "password=Tr0ub4dor(3)"},
	{"settings.ini", "password=P4ss$word"},
	{"settings.ini", "password=abc<def>gh"},
	{"conf.yaml", `password: "Xk9mQ2(ab)vL"`},
	{"login.py", `password = "Xk9mQ2(ab)vL"`},
	{"login.py", `password = 'P@ss$word'`},
	{"login.ts", `  password: string = "Xk9mQ2(ab)vL";`},
	{"conf.yaml", "client_secret: pre${MIDDLE}fix"},
	// Conversions, lists and longer types around the literal.
	{"main.go", `	jwtSecret = []byte("hunter2hunter")`},
	{"main.go", `	password := "hunter2hunter"`},
	{"main.py", `password = SecretStr("hunter2hunter")`},
	{"main.py", `password = 1234567890`},
	{"secrets.go", `var jwtSecret = []byte("hunter2hunter")`},
	{"token.go", `	token := []byte("hunter2hunter")`},
	{"token.go", `	tokens := []string{"hunter2hunter"}`},
	{"credentials.py", `token: Optional[str] = "hunter2hunter"`},
	{"credentials.py", `TOKENS = ["hunter2hunter"]`},
	{"credentials.py", `x = {"user": token("a"), "token": "hunter2hunter"}`},
	// On the next line, where formatters put long ones.
	{"credentials.ts", "export const dbPassword =\n  \"hunter2hunter\";"},
	{"token.go", "	token :=\n\t\t\"hunter2hunter\""},
	{"credentials.py", "TOKEN = (\n    \"hunter2hunter\"\n)"},
	{"main.py", "password = (\n    \"hunter2hunter\"\n)"},
	// Another kind of quote is part of a password.
	{"settings.ini", "password=ab`cdefghij"},
	{"settings.ini", `password=ab"cdefghij`},
	{"settings.ini", "password=``dZr%N%*)wV6$Y"},
	{"login.py", `password = "<7HbnxYnYpFQ>"`},
	{"settings.ini", `password="ab'cdefghij"`},
	{"login.py", "password = \"ab`cdefghij\""},
	{"login.py", `password = "ab\"cdefghij"`},
	{"login.py", `password = b"hunter2hunter"`},
	// Calls that take the secret itself, and fallbacks.
	{"main.go", `	MasterUserPassword: aws.String("hunter2hunter"),`},
	{"main.go", `	Password: pulumi.String("hunter2hunter"),`},
	{"main.py", `password = pydantic.SecretStr("hunter2hunter")`},
	{"main.rs", `    password: String::from("hunter2hunter"),`},
	{"main.py", `password: str = Field(default="hunter2hunter")`},
	{"main.py", `password = config.get("X", "hunter2hunter")`},
	{"main.py", `api_key = os.getenv("X", default="hunter2hunter")`},
	{"main.py", `api_key = os.environ["X"] or "hunter2hunter"`},
	{"main.ts", `  apiKey: process.env["API_KEY"] || "hunter2hunter",`},
	{"main.ts", `  apiKey: process.env["API_KEY"] ?? "hunter2hunter",`},
	{"main.kt", `password = System.getenv("X") ?: "hunter2hunter"`},
	{"main.ts", `  password: isProduction ? "hunter2hunter" : "",`},
	{"main.py", `password = prefix + "hunter2hunter"`},
	{"conf.yaml", `password: {{ .Values.password | default "hunter2hunter" }}`},
	{"conf.yaml", "password: string#hunter2"},
	{"main.py", "password = 0xDEADBEEFCAFE"},
	{"token.ts", `const token = "Bearer hunter2hunter";`},
	// Expressions as formatters wrap them.
	{"a.ts", "  apiKey:\n    process.env.SERVICE_API_KEY || \"hunter2hunter\","},
	{"a.ts", "  this.apiKey =\n    process.env.SERVICE_API_KEY ?? \"hunter2hunter\";"},
	{"a.py", "password = os.environ.get(\n    \"SERVICE_PASSWORD\",\n    \"hunter2hunter\",\n)"},
	{"a.ts", "  password: isProduction\n    ? \"hunter2hunter\"\n    : other,"},
	{"a.ts", "  password: isProduction\n    ? other\n    : \"hunter2hunter\","},
	{"a.ts", "  password: process.env.PASSWORD\n    || \"hunter2hunter\","},
	{"a.kt", "val x = 1\npassword = System.getenv(\"X\")\n    ?: \"hunter2hunter\""},
	// A default argument is a value, also when it reads like a name.
	{"a.py", `api_key = os.getenv("SERVICE_API_KEY", "key-3ax6xnjp29jd6fds4gc373sgvjxteol0")`},
	{"a.py", `api_key = os.getenv("SERVICE_API_KEY", "secret_AbCdEfGh1234567890abcdefXYZ")`},
	{"a.py", `password = os.getenv("DB_PASSWORD", "my-secret-password-123")`},
	{"a.py", `password = os.getenv("DB_PASSWORD", "my-secret-password")`},
	{"a.py", `password = os.getenv("DB_PASSWORD", "correct horse battery staple")`},
	{"a.py", `password = Field(default="my-secret-password")`},
	{"a.py", `password = load("key-3ax6xnjp29jd6fds4gc373sgvjxteol0")`},
	// So is one after a name that is not a quoted text.
	{"a.py", `password = os.getenv(ENV_NAME, "my-secret-password")`},
	{"a.py", `password = os.getenv(ENV_NAME, "correct horse battery staple")`},
	{"a.py", `password = os.getenv(env_name, "my-secret-password")`},
	{"a.py", `password = settings.get(names.DB_PASSWORD, "my-secret-password")`},
	{"a.go", `	password := cmp.Or(os.Getenv("DB_PASSWORD"), "correct horse battery staple")`},
	{"a.go", `	password := pick(os.Getenv("DB_PASSWORD"), "my-secret-password")`},
	{"a.java", `password = env.getOrDefault(NAME, "my-secret-password");`},
	{"a.py", "password = os.getenv(\n    ENV_NAME,\n    \"my-secret-password\",\n)"},
	// A comment does not end an expression that goes on below it.
	{"a.ts", "  apiKey: process.env.KEY // for tests\n    ?? \"hunter2hunter\","},
	{"a.ts", "  apiKey: process.env.KEY || // for tests\n    \"hunter2hunter\","},
	{"a.ts", "  apiKey:\n    // for tests\n    process.env.KEY || \"hunter2hunter\","},
	{"a.ts", "  apiKey: // for tests\n    \"hunter2hunter\","},
	{"a.py", "password = load() \\\n    or \"hunter2hunter\"  # for tests"},
	{"a.kt", "password = System.getenv(\"X\") // it's for tests\n    ?: \"hunter2hunter\""},
	// Configuration within source code needs no quotes.
	{"a.ts", "const env = `\nDB_PASSWORD=hunter2hunter\n`;"},
	{"a.go", "const conf = `\npassword: hunter2hunter\n`"},
	{"a.py", "CONF = \"\"\"\npassword: hunter2hunter\n\"\"\""},
	{"a.php", "$c = <<<EOT\npassword=hunter2hunter\nEOT;"},
	{"a.rb", "c = <<~CONF\n  password=hunter2hunter\nCONF"},
	// A mapping that says "value" holds one.
	{"a.yaml", "password:\n  value: hunter2hunter"},
	{"a.yaml", "db_password:\n  description: The database\n  default: \"hunter2hunter\""},
	// A command and a template can hold it as well.
	{"a.sh", "DB_PASSWORD=$(echo -n 'hunter2hunter' | base64)"},
	{"a.sh", "DB_PASSWORD=$(printf hunter2hunter)"},
	{"a.yaml", `password: "{{db_password|default('hunter2hunter')}}"`},
	{"a.yaml", "password: ${{secrets.X||'hunter2hunter'}}"},
}

func TestSourceNamingACredentialIsReadable(t *testing.T) {
	for _, c := range harmless {
		dir, w := project(t)
		put(t, dir, c.file, "first\n"+c.text+"\n")
		if got := callPath(t, w, "local_read", Args{Path: c.file}); !strings.Contains(got, c.text) {
			t.Errorf("read %s with %q: %s", c.file, c.text, got)
		}
		text := c.text
		if got := callPath(t, w, "local_write", Args{Path: "new-" + c.file, Content: &text}); !strings.HasPrefix(got, "Saved") {
			t.Errorf("write %s with %q: %s", c.file, c.text, got)
		}
	}
}

func TestLiteralSecretsStayRefused(t *testing.T) {
	for _, c := range secretLines {
		dir, w := project(t)
		put(t, dir, c.file, "first\n"+c.text+"\n")
		put(t, dir, "sub/other", "")
		got := callPath(t, w, "local_read", Args{Path: c.file})
		if strings.Contains(got, c.text) || !strings.HasPrefix(got, "Unavailable: line ") {
			t.Errorf("read %s with %q: %s", c.file, c.text, got)
		}
		text := c.text
		if got := callPath(t, w, "local_write", Args{Path: "sub/" + c.file, Content: &text}); !strings.HasPrefix(got, "Not written: line ") {
			t.Errorf("write %s with %q: %s", c.file, c.text, got)
		}
	}
}

func TestCredentialNames(t *testing.T) {
	dir, w := project(t)
	source := []string{"token.go", "tokens.css", "password.tsx", "api_key.rb", "src/credentials.ts"}
	hidden := []string{"token", "token.txt", "tokens.json", "secrets.yaml", "credentials.json", "passwords.kdbx", "server.key", "id_rsa.go", "secrets/a.go", "token.go.bak", ".env.ts"}
	for _, p := range append(source, hidden...) {
		put(t, dir, p, "harmless\n")
	}
	for _, p := range source {
		if got := callPath(t, w, "local_read", Args{Path: p}); got != "harmless\n" {
			t.Errorf("%s: %s", p, got)
		}
	}
	for _, p := range hidden {
		if got := callPath(t, w, "local_read", Args{Path: p}); !strings.Contains(got, "protected name") {
			t.Errorf("%s: %s", p, got)
		}
	}
	list := callPath(t, w, "local_list", Args{Path: "."})
	for _, want := range []string{"token.go\n", "tokens.css\n", "protected name: 11"} {
		if !strings.Contains(list, want) {
			t.Errorf("list lacks %q: %s", want, list)
		}
	}
	if strings.Contains(list, "server.key") {
		t.Errorf("list names a hidden file: %s", list)
	}
}

func TestRefusalsNameTheirRule(t *testing.T) {
	dir, w := project(t)
	put(t, dir, "binary", "a\x00b")
	put(t, dir, "big", strings.Repeat("a", maxFile+1))
	put(t, dir, "key", "x\n-----BEGIN PRIVATE KEY-----")
	put(t, dir, "one", "text")
	put(t, dir, "plain", "text")
	if err := os.Link(filepath.Join(dir, "one"), filepath.Join(dir, "two")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("plain", filepath.Join(dir, "alias")); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]string{
		"binary": "binary", "big": "512 KiB", "key": "line 2", "two": "hard link", "alias": "symlink",
		"missing": "does not exist", "../up": "relative path", ".env": "protected name", ".": "not a file",
	} {
		if got := callPath(t, w, "local_read", Args{Path: p}); !strings.HasPrefix(got, "Unavailable: ") || !strings.Contains(got, want) {
			t.Errorf("%s: %q lacks %q", p, got, want)
		}
	}
	got := callPath(t, w, "local_search", Args{Path: ".", Query: "text"})
	for _, want := range []string{"plain:1: text", "binary", "512 KiB", "symlink", "secret"} {
		if !strings.Contains(got, want) {
			t.Errorf("search lacks %q: %s", want, got)
		}
	}
	broken := "client_secret:\n  hunter2hunter\n"
	if got := callPath(t, w, "local_write", Args{Path: "new.yaml", Content: &broken}); !strings.Contains(got, "line 1") {
		t.Errorf("value on the next line: %s", got)
	}
	broken = "client_secret:\n  aGVsbG8gd29ybGQ=\n"
	if got := callPath(t, w, "local_write", Args{Path: "new.yaml", Content: &broken}); !strings.Contains(got, "line 1") {
		t.Errorf("padded value on the next line: %s", got)
	}
	text := `password = "hunter2hunter"`
	if got := callPath(t, w, "local_write", Args{Path: "new.py", Content: &text}); !strings.Contains(got, "line 1") || strings.Contains(got, "hunter2") {
		t.Errorf("write: %s", got)
	}
}

// One line of a minified file can name a credential very often.
func TestLongLinesAreJudgedQuickly(t *testing.T) {
	const control = "token = options.token;"
	if got := textRefusal("token.js", strings.Repeat(control, maxFile/4/len(control))); got != nil {
		t.Errorf("harmless line refused: %s", got)
	}
	for _, part := range []string{"token=", "token:(", `token="a",`, "password=$a", "secret: [", "token = f(x) || ",
		`token=("a",`, "token=f(A,", "``\npassword=x\n", "`\n`password=x;", "token=a //\n"} {
		start := time.Now()
		// Put the literal last so the scan still has to judge the repeated text.
		text := strings.Repeat(part, maxFile/4/len(part)) + "\n" + `const token = "hunter2hunter";`
		if got := textRefusal("token.js", text); got == nil || got.rule != "possible secret in the text" {
			t.Errorf("%q: expected refusal for the literal token, got %v", part, got)
		}
		// Well below a second, or a few under -race. What this looks for
		// is a time that grows with the square, which takes minutes.
		if took := time.Since(start); took > 30*time.Second {
			t.Errorf("%q: %s", part, took)
		}
	}
}

// Lists of examples missed whole kinds of passwords twice. Random ones, in
// every form a secret is usually written in, find what nobody thought of.
func TestRandomPasswordsStayRefused(t *testing.T) {
	const signs = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ0123456789!#$%&()*+,-./:;<=>?@[]^_`{|}~"
	r := rand.New(rand.NewSource(1)) // the same ones every time
	for _, form := range []struct{ file, line string }{
		{"a.ini", "password=%s"},
		{"a.yaml", "password: %s"},
		{"a.yaml", "password: '%s'"},
		{"a.toml", `api_key = "%s"`},
		{"a.sh", "export DB_PASSWORD='%s'"},
		{"a.py", "password = '%s'"},
		{"a.py", `secret = SecretStr("%s")`},
		{"a.py", `api_key = os.getenv("X", default="%s")`},
		{"a.go", `	password := "%s"`},
		{"a.go", `	Password: aws.String("%s"),`},
		{"a.go", `	secret = []byte("%s")`},
		{"a.ts", `  secret: env.X || "%s",`},
		{"token.go", `	token := "%s"`},
		{"token.py", `TOKENS = ["%s"]`},
		{"a.py", "password = os.getenv(\n    \"X\",\n    \"%s\",\n)"},
		{"a.ts", "  password: production\n    ? \"%s\"\n    : other,"},
		{"a.ts", "  password:\n    process.env.X || \"%s\","},
	} {
		for range 300 {
			password := make([]byte, 12+r.Intn(12))
			for i := range password {
				password[i] = signs[r.Intn(len(signs))]
			}
			if line := fmt.Sprintf(form.line, password); textRefusal(form.file, line) == nil {
				t.Errorf("%s readable: %s", form.file, line)
			}
		}
	}
}
