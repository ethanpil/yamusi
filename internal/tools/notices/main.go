// Command notices writes the licenses of everything that is compiled into yamusi, or compares them
// with the file in the repository. Run it with "make notices", which passes the right arguments.
//
//	notices -web LICENSES.json -platforms "linux/amd64 windows/amd64" [-check] FILE
package main

import (
	"bytes"
	"cmp"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"text/template"

	"github.com/ethanpil/yamusi/internal/command"
)

// goTagLib is the go-taglib version that wasmParts and intro.txt describe. After an update, look
// up there which TagLib and WASI SDK it was built with, and adapt texts, scripts/release, and this.
const goTagLib = "v0.15.1"

const goTagLibModule = "go.senan.xyz/taglib"

// texts are the licenses of code that is only in go-taglib's WebAssembly file, not in its sources.
//
//go:embed texts/*.txt
var texts embed.FS

var wasmParts = []struct{ name, file string }{
	{"utfcpp, in go-taglib", "utfcpp.txt"},
	{"wasi-libc, in go-taglib", "wasi-libc.txt"},
	{"musl, in wasi-libc", "musl.txt"},
	{"cloudlibc, in wasi-libc", "cloudlibc.txt"},
	{"libc++, libc++abi, and compiler-rt of LLVM, in go-taglib", "llvm.txt"},
}

//go:embed intro.txt
var introText string

var intro = template.Must(template.New("intro").Parse(introText))

// component is one program or library, with the text of all its license files.
type component struct{ name, text string }

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "notices: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	web := flag.String("web", "", "`File` with the web app's licenses, which Vite writes")
	platforms := flag.String("platforms", "", "`Systems` that yamusi is built for, such as \"linux/amd64 linux/arm64\"")
	check := flag.Bool("check", false, "Only check whether the file is up to date")
	flag.Parse()
	if flag.NArg() != 1 || *web == "" || *platforms == "" {
		return errors.New("needs -web, -platforms, and the name of one file")
	}
	file := flag.Arg(0)
	want, err := notices(*web, strings.Fields(*platforms))
	if err != nil {
		return err
	}
	if !*check {
		return os.WriteFile(file, want, 0o644)
	}
	got, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	if !bytes.Equal(got, want) {
		return fmt.Errorf("%s is out of date: run \"make notices\"", file)
	}
	return nil
}

func notices(web string, platforms []string) ([]byte, error) {
	components, err := goComponents(platforms)
	if err != nil {
		return nil, err
	}
	fromNPM, err := webComponents(web)
	if err != nil {
		return nil, err
	}
	components = append(components, fromNPM...)
	for _, part := range wasmParts {
		text, err := texts.ReadFile("texts/" + part.file)
		if err != nil {
			return nil, err
		}
		components = append(components, component{part.name, string(text)})
	}
	return format(components)
}

// goComponents finds the modules that are in the program on any of the platforms, and Go itself.
func goComponents(platforms []string) ([]component, error) {
	root, err := goCommand("", "env", "GOROOT")
	if err != nil {
		return nil, err
	}
	text, err := licensesIn(root)
	if err != nil {
		return nil, err
	}
	components := []component{{"Go standard library and runtime", text}}
	seen := map[string]bool{}
	for _, platform := range platforms {
		list, err := goCommand(platform, "list", "-deps", "-f",
			"{{with .Module}}{{if not .Main}}{{.Path}}\t{{.Version}}\t{{.Dir}}{{end}}{{end}}", "./cmd/yamusi")
		if err != nil {
			return nil, err
		}
		for line := range strings.Lines(list) {
			module := strings.Split(strings.TrimSpace(line), "\t")
			if len(module) != 3 || seen[module[0]] {
				continue
			}
			seen[module[0]] = true
			if module[0] == goTagLibModule && module[1] != goTagLib {
				return nil, fmt.Errorf("go-taglib changed to %s: see the comment at goTagLib in internal/tools/notices/main.go", module[1])
			}
			text, err := licensesIn(module[2])
			if err != nil {
				return nil, err
			}
			components = append(components, component{module[0] + " " + module[1], text})
		}
	}
	if !seen[goTagLibModule] {
		return nil, errors.New("go-taglib is gone: remove what is about it from internal/tools/notices and scripts/release")
	}
	return components, nil
}

// goCommand runs the go command for a platform, such as linux/arm64, or for this one if it is empty.
func goCommand(platform string, args ...string) (string, error) {
	cmd := command.New(context.Background(), "go", args...)
	cmd.Env = append(cmd.Env, "CGO_ENABLED=0")
	if platform != "" {
		system, arch, _ := strings.Cut(platform, "/")
		// The variant, such as v7, doesn't change which modules are used.
		arch, _, _ = strings.Cut(arch, "/")
		cmd.Env = append(cmd.Env, "GOOS="+system, "GOARCH="+arch)
	}
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("run go %s: %w", args[0], err)
	}
	return strings.TrimSpace(string(out)), nil
}

var licenseFile = regexp.MustCompile(`(?i)^(un)?(licen[sc]e|copying|copyright|notice|patents)([-_.].*)?$`)

// licensesIn returns all license files at the top of a directory. A dependency without one fails,
// because somebody has to look at it.
func licensesIn(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	var found []string
	for _, entry := range entries {
		if entry.IsDir() || !licenseFile.MatchString(entry.Name()) {
			continue
		}
		text, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			return "", err
		}
		found = append(found, tidy(string(text)))
	}
	if len(found) == 0 {
		return "", fmt.Errorf("%s has no license file", dir)
	}
	return strings.Join(found, "\n\n"), nil
}

// webComponents reads what Vite found in the web app. It knows only packages that are really used.
func webComponents(file string) ([]component, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var packages []struct{ Name, Version, Text string }
	if err := json.Unmarshal(b, &packages); err != nil {
		return nil, fmt.Errorf("read %s: %w", file, err)
	}
	if len(packages) == 0 {
		return nil, fmt.Errorf("%s names no packages", file)
	}
	var components []component
	for _, p := range packages {
		if strings.TrimSpace(p.Text) == "" {
			return nil, fmt.Errorf("the npm package %s has no license text", p.Name)
		}
		components = append(components, component{p.Name + " " + p.Version, p.Text})
	}
	return components, nil
}

// format puts components with the same text together, in alphabetical order.
func format(components []component) ([]byte, error) {
	names := map[string][]string{}
	for _, c := range components {
		text := tidy(c.text)
		names[text] = append(names[text], c.name)
	}
	type group struct{ title, text string }
	var groups []group
	for text, together := range names {
		slices.SortFunc(together, compareNames)
		groups = append(groups, group{strings.Join(together, "\n"), text})
	}
	slices.SortFunc(groups, func(a, b group) int { return compareNames(a.title, b.title) })

	var out bytes.Buffer
	if err := intro.Execute(&out, map[string]string{"GoTagLib": goTagLib}); err != nil {
		return nil, err
	}
	line := strings.Repeat("=", 80)
	for _, g := range groups {
		fmt.Fprintf(&out, "\n%s\n%s\n%s\n\n%s\n", line, g.title, line, g.text)
	}
	return out.Bytes(), nil
}

func compareNames(a, b string) int {
	return cmp.Or(strings.Compare(strings.ToLower(a), strings.ToLower(b)), strings.Compare(a, b))
}

// tidy removes what differs between copies of the same text: line endings and spaces around it.
func tidy(text string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t")
	}
	return strings.Trim(strings.Join(lines, "\n"), "\n")
}
