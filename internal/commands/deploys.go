package commands

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

// tool is a program that brings something to where others use it. Each is a list of words, and "a/b" is b right behind a.
type tool struct {
	live   string // commands that do
	calm   string // commands that don't, so that what comes behind them doesn't count
	values string // options with a value in the next word
	tries  string // options with which it only says what it would do
	alone  bool   // it does without a command too
}

const (
	ofPackages = "-C -w -F -j --jobs --include --exclude --from --since --prefix --workspace --registry --tag --access --otp --cache --userconfig --loglevel --filter --dir --cwd --reporter --publish-branch --workspace-concurrency"
	packages   = `access add adduser audit bin bugs build-only cache ci config dedupe deprecate diff dist-tag doctor edit explain explore fetch find fund help i import in info init install
		install-test it licenses link list ll ln login logout ls node-gyp org outdated owner pack patch pkg plugin ping prefix profile prune query rb rebuild remove repo restart rm root
		sbom search self-update set setup shrinkwrap star start stop store t team test token un unlink up update upgrade version versions view whoami why`
	trial = "--dry-run"
)

var tools = map[string]tool{
	"terraform": {"apply destroy", "console fmt get graph import init metadata output plan providers show state test validate version workspace", "-var -var-file -target", "", false},
	"tofu":      {"apply destroy", "console fmt get graph import init metadata output plan providers show state test validate version workspace", "-var -var-file -target", "", false},
	"terragrunt": {"apply destroy run-all/apply run-all/destroy run/apply run/destroy", "fmt graph init output plan run-all/plan run-all/output run-all/validate show state validate",
		"--terragrunt-working-dir --terragrunt-config --working-dir --config", "", false},
	"pulumi": {"up update destroy", "about config login logout logs new plugin preview stack whoami", "-s --stack -C --cwd -c --config -m --message", "", false},
	"cdk": {"deploy destroy publish-assets rollback", "acknowledge context diff docs doctor init ls list metadata notices synth synthesize",
		"-a --app -c --context --profile --region -o --output --toolkit-stack-name -r --role-arn --ca-bundle-path --proxy -p --plugin --parameters --concurrency --tags", "", false},
	"cdktf":      {"deploy apply destroy", "convert debug diff get init list login output plan synth watch", "-a --app -o --output --parallelism", "", false},
	"cdk-assets": {"publish", "ls", "-p --path", "", false},
	"sst":        {"deploy remove", "add bind build console dev diff init install secrets shell", "--stage --profile --region", "", false},
	"serverless": {"deploy remove rollback", "create info invoke/local logs metrics offline package plugin print", "-s --stage -r --region -c --config --aws-profile --param", "", false},
	"sls":        {"deploy remove rollback", "create info invoke/local logs metrics offline package plugin print", "-s --stage -r --region -c --config --aws-profile --param", "", false},
	"sam":        {"deploy delete sync", "build init list local logs package traces validate", "-t --template --template-file --stack-name --profile --region --config-env --config-file --s3-bucket", "", false},
	"kubectl": {"apply create delete replace patch edit scale set run expose drain rollout/restart rollout/undo rollout/pause rollout/resume",
		`api-resources api-versions attach auth certificate cluster-info completion config cp debug describe diff exec explain get kustomize logs options plugin port-forward proxy rollout top
			version wait`,
		"-n --namespace --context --kubeconfig --cluster --user -s --server --as --token -f --filename -k --kustomize -o --output -l --selector -c --container --request-timeout --image", trial, false},
	"helm": {"install upgrade uninstall delete rollback push", "completion create dep dependency env get history lint list ls package plugin pull registry repo search show status template test verify version",
		"-n --namespace --kube-context --kubeconfig -f --values --set --set-string --set-file --version --timeout --description --repo", trial, false},
	"helmfile": {"sync apply destroy", "build deps diff fetch lint list status template test", "-f --file -e --environment -l --selector -n --namespace --kube-context --args", "", false},
	"netlify": {"deploy", "api build completion dev env functions init link login logs logout open recipes serve sites status unlink watch", "-d --dir -s --site -a --auth -m --message --filter --cwd --alias -f --functions",
		"", false},
	"wrangler": {"deploy publish rollback", "check complete d1 delete-class dev docs init kv login logout pages/dev pages/project pages/download queues r2 secret tail types versions/list versions/view whoami",
		"-c --config -e --env --name --cwd --env-file --message --tag --compatibility-date", trial, false},
	"firebase": {"deploy hosting:channel:deploy hosting:clone functions:delete", "emulators:start emulators:exec functions:log init login logout projects:list serve use", "-P --project --only --except -m --message --token -c --config", trial, false},
	"fly": {"deploy launch scale", "apps/list auth checks config dig doctor ips logs ping proxy releases scale/show ssh status version", "-a --app -c --config -r --region -o --org -i --image --dockerfile -e --env", "",
		false},
	"railway": {"up deploy redeploy", "connect docs domain environment init link list login logout logs open run shell ssh status unlink variables whoami", "-s --service -e --environment -p --project", "", false},
	"eb":      {"deploy create terminate", "config console events health init list local logs open printenv ssh status use", "--profile -r --region -l --label -m --message --timeout", "", false},
	"heroku":  {"container:push container:release releases:rollback pipelines:promote", "auth:login config local logs open ps releases run", "-a --app -r --remote", "", false},
	"gcloud": {"deploy delete submit", "auth components config describe help info init list log logs read tail topic version", "--project --account --region --zone --format --filter --configuration --source --image --tag --limit", "",
		false},
	"az":       {"deploy up delete group/create", "account configure find help interactive list login logout logs show version", "-g --resource-group -n --name --subscription -o --output --query -l --location", "", false},
	"cap":      {"deploy", "install", "-f --rakefile -t --trace --roles --hosts", "-n --dry-run", false},
	"skaffold": {"run deploy", "build config debug dev diagnose init render test", "-f --filename -p --profile -n --namespace -t --tag --kube-context", "", false},
	"argocd":   {"sync", "account cert cluster context diff get history list login logs version", "--server --auth-token --grpc-web-root-path --config", trial, false},
	"cargo": {"publish", "add b bench build c check clean clippy doc fetch fix fmt info init install metadata new nextest r remove run search t test tree uninstall update version",
		"--manifest-path -p --package --registry --index --token --color -Z --config --target-dir --target -j --jobs -F --features -C", "-n --dry-run", false},
	"poetry": {"publish", "about add build cache check config debug env export init install list lock new remove run search self shell show sync update version", "-r --repository -u --username -p --password -C --directory --project -P",
		trial, false},
	"uv":    {"publish", "add build cache export help init lock pip python remove run self sync tool tree venv version", "--index --publish-url -u --username -p --password -t --token --project --directory --config-file", trial, false},
	"hatch": {"publish", "build clean config dep env fmt new project run shell status test version", "-e --env -p --project -r --repo -u --user -a --auth --config", "", false},
	"pdm": {"publish", "add build cache config export fix import info init install list lock new outdated python remove run search self show sync update use venv", "-p --project -r --repository -u --username -P --password",
		"", false},
	"rye":        {"publish", "add build config fetch fmt init install lint list lock make-req pin remove run self show sync test toolchain tools version", "--repository --repository-url -u --username --token --pyproject", "", false},
	"flit":       {"publish", "build init install", "-f --ini-file --repository --pypirc --format", "", false},
	"twine":      {"upload", "check register", "-r --repository --repository-url -u --username -p --password -c --comment --config-file", "", false},
	"gem":        {"push yank", "build check cleanup contents dependency environment fetch help info install list outdated search server signin sources specification uninstall unpack update which", "-k --key --host", "", false},
	"goreleaser": {"release", "build changelog check completion healthcheck init jsonschema", "-f --config -p --parallelism --timeout --skip --release-notes", "--snapshot", false},
	"npm":        {"publish pub unpublish", packages, ofPackages, trial, false},
	"pnpm":       {"publish", packages, ofPackages, trial, false},
	"yarn":       {"publish npm/publish", packages, ofPackages, "-n --dry-run", false},
	"bun":        {"publish", packages + " build create repl", ofPackages + " -r --preload --env-file --config -c --port", trial, false},
	"deno":       {"deploy publish", "add bench cache check compile coverage doc eval fmt info init install jupyter lint lsp outdated remove repl serve test types uninstall upgrade", "-c --config --import-map --lock --location --cert --seed -L --log-level", trial, false},
	"lerna":      {"publish", "add bootstrap changed clean create diff exec import init link list ls run version", "--scope --ignore --since --concurrency --loglevel", "", false},
	"changeset":  {"publish", "add init pre status version", "--tag --otp", "", false},
	"vercel": {"", "alias/ls build certs/ls dev dns/ls domains/inspect domains/ls env git help init inspect install link list login logout logs ls project/inspect project/ls projects/ls pull switch teams telemetry whoami",
		"-t --token -S --scope --cwd -A --local-config -Q --global-config -e --env -b --build-env -m --meta --regions --target", "--version -v", true},
	"semantic-release": {"", "", "-b --branches -e --extends -p --plugins -r --repository-url -t --tag-format", "-d --dry-run --version -v", true},
	"gh-pages":         {"", "", "-d --dist -s --src -b --branch -e --dest -m --message -g --tag -r --repo -o --remote -u --user", "-n --no-push --version -V", true},
	"ansible-playbook": {"", "", "-i --inventory -e --extra-vars -l --limit -t --tags --skip-tags -u --user --vault-password-file -f --forks", "-C --check --syntax-check --list-tasks --list-hosts --list-tags --version", true},
	"write-s3object":   {"", "", "", "-whatif", true},
	"supabase": {"functions/deploy db/push config/push", "branches/list db functions/list functions/new functions/serve gen init link login logout migration projects/list services start status stop test",
		"--project-ref --workdir --profile", "--dry-run --local", false},
	"prisma":  {"migrate/deploy", "debug format generate init studio validate version", "--schema --config", "", false},
	"convex":  {"deploy", "auth codegen dashboard data dev docs env export logs run", "--cmd --env-file --preview-create --preview-name", trial, false},
	"eas":     {"deploy submit update", "build branch/list build:list channel/list config credentials device env init login whoami", "-p --platform -e --profile -m --message --branch --channel", "", false},
	"amplify": {"push publish delete", "add configure console env init mock pull status", "--envName", "", false},
	"dotnet":  {"nuget/push", "add build clean format list new nuget pack publish remove restore run sln test tool watch", "", "", false},
	"nuget":   {"push", "add config help init install list locals pack restore sources spec", "", "", false},
	"turbo": {"", "daemon gen generate info link login logout ls prune query scan unlink",
		"-F --filter --cache-dir --cache-workers --concurrency --output-logs --env-mode --token --team --api --cwd --log-order --log-prefix --remote-only", "--dry --dry-run --graph", false},
	"nx": {"", "add connect daemon format graph init list login migrate repair report reset show sync view-logs watch",
		"-t --target --targets -p --project --projects --configuration -c --base --head --files --parallel --exclude --runner --output-style --skip-nx-cache", "-d --dry-run --graph", false},
	"gsutil": {"rm rb mb rewrite setmeta", "cat config du hash help ls stat test version", "-o -h -u", "-n", false},
	// Programs that run what a file of the project calls so
	"make": {"", "", "-C --directory -f --file --makefile -I --include-dir -o --old-file -W --what-if --new-file", "-n --just-print --dry-run --recon -q --question", false},
	"just": {"", "", "-f --justfile -d --working-directory --shell --dotenv-path --dotenv-filename --color", "", false}, "task": {"", "", "-d --dir -t --taskfile -o --output -C --concurrency -I --interval", "", false},
	"rake": {"", "", "-f --rakefile -C --directory -r --require -I --libdir -R --rakelibdir -m -j --jobs", "-n --dry-run -T --tasks -P --prereqs", false}, "gulp": {"", "", "-f --gulpfile --cwd --require", "-T --tasks", false},
	"grunt": {"", "", "-b --base --gruntfile --tasks", "", false}, "mage": {"", "", "-d -w -t -goos -goarch", "-l", false}, "ant": {"", "", "-f -file -buildfile -lib -logfile", "-p -projecthelp", false},
	"mvn":    {"", "", "-pl --projects -f --file -P --activate-profiles -s --settings -gs --global-settings -t --toolchains -T --threads -l --log-file -rf --resume-from -D --define", "", false},
	"gradle": {"", "", "-p --project-dir -b --build-file -c --settings-file -g --gradle-user-home -I --init-script -x --exclude-task --console --max-workers --tests -P -D", "-m --dry-run", false},
}

// The same programs with another name, also as packages of npm.
var called = map[string]string{
	"flyctl": "fly", "ntl": "netlify", "netlify-cli": "netlify", "firebase-tools": "firebase", "aws-cdk": "cdk", "cdktf-cli": "cdktf", "@changesets/cli": "changeset", "eas-cli": "eas",
	"@railway/cli": "railway", "@aws-amplify/cli": "amplify", "vc": "vercel", "mvnw": "mvn", "gradlew": "gradle", "awscli": "aws", "oc": "kubectl", "@sst/cli": "sst", "@pulumi/cli": "pulumi",
}

var (
	// packaging are programs for packages, which run scripts of the project and programs of packages too.
	packaging = []string{"npm", "pnpm", "yarn", "bun", "deno", "lerna"}
	// tasks are programs that run what a file of the project calls by their words.
	tasks = []string{"make", "just", "task", "rake", "gulp", "grunt", "mage", "ant", "mvn", "gradle", "turbo", "nx"}
)

var (
	// A name with one of these words in it, as in "scripts/deploy-prod.sh" or "deploy:prod"
	live = regexp.MustCompile(`(?i)(^|[^a-z])(deploy|publish)([^a-z]|$)|(^|[a-z0-9])(Deploy|Publish)`)
	// and with one of these it only looks at that, or whether it would work
	tried = regexp.MustCompile(`(?i)(^|[^a-z])(test|tests|spec)([^a-z]|$)|[-_:.](check|dry|dry-?run)(\.[a-z0-9]+)?$|deploy.*[-_:.](lint|plan|diff|status|logs)(\.[a-z0-9]+)?$`)
)

func goesLive(name string) bool {
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	return (live.MatchString(name) || name == "release") && !tried.MatchString(name)
}

// deploying says that it is a Deploy, because of these words.
func (f *Found) deploying(words ...string) {
	f.Deploy = true
	f.deploys = append(f.deploys, words)
}

// goes is deploying when the name of a script says that it goes live.
func (f *Found) goes(script string) {
	if goesLive(script) {
		f.deploying(script)
	}
}

// used are the words behind a tool, without its options.
type used struct {
	words []string
	at    []int // where each is
	flags []flag
}

func (t tool) read(args []string) (u used) {
	values, tries := strings.Fields(t.values), strings.Fields(t.tries)
	ended := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case ended || !strings.HasPrefix(a, "-") || a == "-":
			u.words, u.at = append(u.words, a), append(u.at, i)
		case a == "--":
			ended = true
		default:
			name, value, has := strings.Cut(a, "=")
			if !has && i+1 < len(args) && (slices.Contains(values, name) || slices.Contains(tries, name) && slices.Contains(off, args[i+1])) {
				i++
				value = args[i]
			}
			u.flags = append(u.flags, flag{name, value})
		}
	}
	return u
}

// off are the values with which an option doesn't count.
var off = []string{"false", "none", "0", "no"}

// only says that it just tells what it would do, or how it is used.
func (t tool) only(u used) bool {
	values, tries := strings.Fields(t.values), append(strings.Fields(t.tries), "--help", "-help", "-h")
	return slices.ContainsFunc(u.flags, func(f flag) bool {
		if len(f.name) > 2 {
			f.name = strings.ToLower(f.name)
		}
		return slices.Contains(tries, f.name) && !slices.Contains(values, f.name) && !slices.Contains(off, strings.ToLower(f.value))
	})
}

// command is the first of its words that is one of its commands, and whether that one goes live. Another word before it can be the value of an option that isn't
// known.
func (t tool) command(words []string) (at int, goes bool) {
	live, calm := strings.Fields(t.live), strings.Fields(t.calm)
	words = words[:min(len(words), 4)]
	for i, w := range words {
		if i+1 < len(words) {
			if both := w + "/" + words[i+1]; slices.Contains(live, both) {
				return i + 1, true
			} else if slices.Contains(calm, both) {
				return i, false
			}
		}
		if goes := slices.Contains(live, w); goes || slices.Contains(calm, w) {
			return i, goes
		}
	}
	if i := slices.IndexFunc(words, hazy); i >= 0 {
		return i, true
	}
	return -1, false
}

// tool is what a program does that is in one of these tables. The first of args is the program as it was called.
func (f *Found) tool(name string, args []string, depth int) {
	rest := args[1:]
	if other, ok := called[name]; ok {
		name = other
	}
	if word, ok := images(name, rest); ok {
		f.deploying(args[0], word)
		return
	}
	if name == "aws" {
		if word, ok := amazon(rest); ok {
			f.deploying(args[0], word)
		}
		return
	}
	t, ok := tools[name]
	if !ok {
		return
	}
	u := t.read(rest)
	if slices.Contains(packaging, name) && f.script(name, args, u, depth) || t.only(u) {
		return
	}
	switch {
	case slices.Contains(tasks, name):
		if word, ok := task(name, u); ok {
			f.deploying(args[0], word)
		}
		return
	case name == "gsutil" || name == "gcloud" && len(u.words) > 1 && u.words[0] == "storage":
		i := slices.IndexFunc(u.words, func(w string) bool { return w == "cp" || w == "mv" || w == "rsync" })
		if i >= 0 {
			if last := u.words[len(u.words)-1]; strings.HasPrefix(last, "gs://") || hazy(last) || u.words[i] == "mv" {
				f.deploying(args[0], u.words[i])
			}
			return
		}
	}
	switch i, goes := t.command(u.words); {
	case goes:
		f.deploying(args[0], u.words[i])
	case i < 0 && t.alone:
		f.deploying(args[0])
	}
}

// task is the first one that goes live of those that such a program is told to run.
func task(name string, u used) (word string, ok bool) {
	words := slices.DeleteFunc(slices.Clone(u.words), func(w string) bool { return strings.Contains(w, "=") })
	switch {
	case len(words) > 0 && slices.Contains(strings.Fields(tools[name].calm), words[0]):
		return "", false
	case name == "nx": // "nx run web:deploy:production" and "nx deploy web"
		if len(words) > 1 && words[0] == "run" {
			words = strings.Split(words[1], ":")[1:]
		} else if len(words) > 1 {
			words = words[:1]
		}
		for _, o := range u.flags {
			if slices.Contains([]string{"-t", "--target", "--targets"}, o.name) {
				words = append(words, strings.Split(o.value, ",")...)
			}
		}
	}
	i := slices.IndexFunc(words, func(w string) bool {
		if name == "gradle" { // what is before it is a folder
			w = w[strings.LastIndex(w, ":")+1:]
		}
		return goesLive(w)
	})
	if i < 0 {
		return "", false
	}
	return words[i], true
}

// script is for programs that run a script of the project, or a program of a package: all behind that is for the script, also --dry-run. It isn't ok when this is
// one of their own commands.
func (f *Found) script(name string, args []string, u used, depth int) (ok bool) {
	if len(u.words) == 0 {
		return false
	}
	first := u.words[0]
	from := func(i int) []string { return args[1+u.at[i]:] } // all from that word on
	again := func(i int) bool {
		f.more(call(append([]string{args[0]}, from(i)...), depth+1))
		return true
	}
	switch {
	case slices.Contains([]string{"run", "run-script", "rum", "urn"}, first) || name == "deno" && first == "task":
		if len(u.words) > 1 && goesLive(u.words[1]) {
			f.deploying(args[0], u.words[1])
		}
		return true
	case first == "exec" || first == "dlx" || first == "x":
		command := from(0)[1:]
		if end := slices.Index(command, "--"); end >= 0 && name == "lerna" {
			command = command[end:]
		}
		f.more(started("npx", command, depth))
		return true
	case name == "yarn" && first == "workspace" && len(u.words) > 2:
		return again(2)
	case name == "yarn" && first == "workspaces" && len(u.words) > 2:
		if u.words[1] == "foreach" {
			return again(2)
		}
		return again(1)
	}
	if i, _ := tools[name].command(u.words[:min(len(u.words), 2)]); i == 0 || i == 1 && first == "npm" || name == "npm" || name == "lerna" {
		return false
	}
	// The others run a script without "run" too, and a program of a package
	if goesLive(first) {
		f.deploying(args[0], first)
	} else {
		f.more(call(append([]string{unversioned(first)}, from(0)[1:]...), depth+1))
	}
	return true
}

// unversioned is the program of a package, by its name without the version, as in "wrangler@4".
func unversioned(name string) string {
	if at := strings.LastIndex(name, "@"); at > 0 {
		name = name[:at]
	}
	if other, ok := called[name]; ok {
		return other
	}
	return name
}

// Commands of AWS that change something, and those with such a name that don't.
var (
	changes = regexp.MustCompile(`^(admin-)?(create|update|delete|put|deploy|start|stop|terminate|run|publish|invoke|execute|send|modify|attach|detach|remove|register|deregister|change|reboot|reset|restore|rollback|promote|associate|disassociate|enable|disable|set|replace|add|cancel|purge|copy|import|authorize|revoke|allocate|release|batch-write|batch-delete|transact-write|schedule|push|tag|untag)(-|$)`)
	calmer  = []string{"configure", "sso", "logs/start-query", "logs/start-live-tail", "athena/start-query-execution", "eks/update-kubeconfig", "codeartifact/login"}
)

const ofAmazon = `--profile --region --output --query --endpoint-url --ca-bundle --cli-read-timeout --cli-connect-timeout --color --cli-binary-format --acl --exclude --include --cache-control
	--content-type --content-encoding --content-disposition --storage-class --grants --sse --sse-kms-key-id --metadata --metadata-directive --expires --page-size --expected-size --source-region`

func amazon(args []string) (word string, ok bool) {
	t := tool{values: ofAmazon, tries: "--dryrun --dry-run --generate-cli-skeleton"}
	u := t.read(args)
	if len(u.words) < 2 || t.only(u) || slices.Contains(u.words, "help") || slices.Contains(calmer, u.words[0]) || slices.Contains(calmer, u.words[0]+"/"+u.words[1]) {
		return "", false
	}
	service, does := u.words[0], u.words[1]
	if service != "s3" {
		return does, changes.MatchString(does)
	}
	there := func(a string) bool { return strings.HasPrefix(a, "s3://") || hazy(a) }
	switch does {
	case "rm", "rb", "mb", "website":
		return does, true
	case "cp", "sync":
		return does, len(u.words) < 4 || slices.ContainsFunc(u.words[3:], there)
	case "mv": // it takes them away there as well
		return does, slices.ContainsFunc(u.words[2:], there)
	}
	return "", false
}

// Options of Docker and of its groups of commands that have a value, those groups, and its commands that have names and other commands behind them but bring nothing
// to a registry.
const (
	ofDocker = "--config -c --context -H --host -l --log-level --tlscacert --tlscert --tlskey -f --file -p --project-name --profile --env-file --project-directory --ansi --progress --parallel --builder"
	groups   = "compose image manifest buildx builder container plugin"
	local    = `attach commit config cp create diff down events exec export history images import info inspect kill load login logout logs ls network pause port ps pull rename restart rm rmi run
		save search start stats stop system tag top unpause up update version volume wait`
)

// images says whether an image or a part of it goes to a registry, and which word says so.
func images(name string, args []string) (word string, ok bool) {
	if words, known := registries[name]; !known || words != nil || name == "buildctl" {
		return Uploads(name, args)
	}
	u := tool{values: ofDocker}.read(args)
	words := u.words
	if slices.ContainsFunc(u.flags, func(f flag) bool { return f.name == "--help" }) {
		return "", false
	}
	if len(words) > 1 && words[0] == "stack" {
		return words[1], words[1] == "deploy" || words[1] == "up"
	}
	if len(words) > 1 && slices.Contains(strings.Fields(groups), words[0]) {
		words = words[1:]
	}
	if len(words) == 0 {
		return "", false
	}
	switch does := words[0]; {
	case does == "build" || does == "b" || does == "bake": // the names of images and files behind it can be any word
		return Uploads(name, slices.DeleteFunc(slices.Clone(args), func(a string) bool { return a == "push" }))
	case slices.Contains(strings.Fields(local), does):
		return "", false
	case hazy(does):
		return does, !slices.ContainsFunc(words, func(w string) bool { return w == "build" || slices.Contains(strings.Fields(local), w) })
	}
	return Uploads(name, args)
}

// Programs that upload images, besides Docker and those that take the same words.
var registries = map[string][]string{
	"skopeo": {"copy", "sync", "delete"}, "crane": {"push", "copy", "cp", "append", "mutate", "rebase", "tag", "delete"}, "oras": {"push", "copy", "cp", "attach", "tag", "delete"},
	"regctl": {"copy", "cp", "import", "mod", "put", "delete"}, "ko": {"build", "publish", "apply", "create", "resolve"}, "buildctl": nil,
	"docker": nil, "podman": nil, "nerdctl": nil, "buildah": nil, "docker-compose": nil, "podman-compose": nil, "docker-buildx": nil, "buildx": nil,
}

// Uploads says whether an image or a part of it goes to a registry, and which word says so. All words count and not only the first ones, because there can
// be any number of options with values before that one, and a build can push as well.
func Uploads(name string, args []string) (word string, ok bool) {
	words, known := registries[name]
	if !known {
		return "", false
	}
	for i, a := range args {
		if a == "push" || slices.Contains(words, a) || a == "create" && slices.Contains(args[:i], "imagetools") ||
			a == "--push" || strings.HasPrefix(a, "--push=") && a != "--push=false" {
			return a, true
		}
		option, value, has := strings.Cut(a, "=")
		if !has && i+1 < len(args) {
			value = args[i+1]
		}
		if strings.HasPrefix(a, "-o") && a != "-o" { // such as -otype=registry
			option, value = "-o", a[2:]
		}
		if slices.Contains([]string{"-o", "--output", "--cache-to", "--export-cache"}, option) && (strings.Contains(value, "registry") || strings.Contains(value, "push")) {
			return a, true
		}
	}
	return "", false
}

// runners are programs that run a file, which can have a name that says what it is for, with their options.
var runners = map[string]map[string]byte{
	"node": ofNode, "tsx": ofNode, "ts-node": ofNode, "python": ofPython, "python3": ofPython, "py": ofPython,
	"ruby":   known("0? a c d l n p s v w x S C: E: I: K? r: W? F: e$ i? T? yjit jit encoding: verbose version"),
	"perl":   known("0? a c f n p s S t T u U v w W X C? D: F: I: M? m? V? i? l? x? e$ E$"),
	"php":    known("a e i l m n q s v w C H B: E: F: R: S: T: c: d: f: t: z: r$ define: ini lint syntax-check server: version"),
	"source": known(), ".": known(), "invoke-item": known(), "ii": known(),
}

var (
	ofNode = known(`c i v h C: e$ p$ r: check conditions: enable-source-maps env-file-if-exists: env-file: eval$ experimental-default-type: experimental-loader: experimental-strip-types
		experimental-transform-types import: input-type: inspect? inspect-brk? interactive loader: max-old-space-size: no-warnings preserve-symlinks print$ require: stack-trace-limit: test
		test-concurrency: test-name-pattern: test-reporter-destination: test-reporter: title: trace-warnings tsconfig: unhandled-rejections: version watch watch-path: P: T`)
	ofPython = known("B E I O P R S V b d h i q s u v x W: X: c$ m$ check-hash-based-pycs: version help")
)

// looking are the options with which they only see whether they could run it, or find what they run by themselves.
var looking = map[string][]string{"node": {"c", "check", "test"}, "ruby": {"c"}, "perl": {"c"}, "php": {"l", "lint", "syntax-check"}}

// runs is what a runner does with a file.
func (f *Found) runs(name string, args []string, depth int) {
	b := take(args, runners[name], true)
	words := b.words
	for _, o := range b.flags {
		switch {
		case o.name == "m" && runners[name]["m"] == '$' && len(words) > 0: // a module of Python, such as twine
			f.goes(words[0])
			f.tool(program(words[0]), words, depth)
			return
		case runners[name][o.name] == '$' || slices.Contains(looking[name], o.name):
			return
		case o.name == "f" && name == "php":
			f.goes(o.value)
		}
	}
	if len(words) > 1 && words[0] == "watch" && name == "tsx" {
		words = words[1:]
	}
	if len(words) == 0 {
		return
	}
	f.goes(words[0])
	f.tool(strings.TrimSuffix(program(path.Base(words[0])), ".js"), words, depth) // such as "node node_modules/.bin/cdk deploy"
}

// launchers are programs that start what is behind one of their commands, with their options. That many words are in front of it, such as a name, and with -1 any
// number.
var launchers = map[string]struct {
	commands string
	options  map[string]byte
	before   int
}{
	"bundle": {"exec", known("gemfile: keep-file-descriptors"), 0},
	"poetry": {"run", known("C: P: q v n directory: project: no-interaction no-plugins quiet verbose"), 0},
	"pipenv": {"run", known("q v python: verbose quiet"), 0},
	"pdm":    {"run", known("p: s: q v project: site-packages"), 0},
	"hatch":  {"run", known("e: p: env: project: q v"), 0},
	"rye":    {"run", known("pyproject: q v"), 0},
	"uv": {"run", known(`P: U m$ n p: q s v w: active all-extras all-groups all-packages compile-bytecode config-file: default-index: dev directory: env-file: exact extra: find-links: frozen
		group: index-url: index: isolated link-mode: locked module$ native-tls no-build no-cache no-config no-dev no-env-file no-group: no-progress no-project no-sync offline only-dev
		only-group: package: project: python: quiet refresh refresh-package: reinstall script upgrade verbose with-editable: with-requirements: with:`), 0},
	"aws-vault": {"exec", known("b: d: j n s t: backend: debug duration: ec2-server ecs-server json mfa-token: no-session prompt: region: server"), 1},
	"op":        {"run", known("account: cache config: env-file: no-masking session:"), 0},
	"doppler":   {"run", known("c: p: t: command! config: fallback: mount: name-transformer: only-secrets: preserve-env? project: silent token:"), 0},
	"dotenv":    {"", known("c? e: f: o p: q v: override quiet"), 0},
	"dotenvx":   {"run", known("e: f: q env-file: env: overload quiet"), 0},
	"mise":      {"exec x", known("C: c! j: q v y cd: command! env: jobs: raw"), -1},
	"asdf":      {"exec", known(), 0}, "rbenv": {"exec", known(), 0}, "pyenv": {"exec", known(), 0}, "nodenv": {"exec", known(), 0},
	"volta":  {"run", known("bundled-npm no-yarn node: npm: pnpm: quiet verbose yarn:"), 0},
	"fnm":    {"exec", known("using:"), 0},
	"direnv": {"exec", known(), 1},
	"conda":  {"run", known("n: p: v cwd: live-stream name: no-capture-output prefix:"), 0}, "mamba": {"run", known("n: p: v cwd: live-stream name: no-capture-output prefix:"), 0},
	"chamber":   {"exec", known("b: backend: pristine strict"), 1},
	"infisical": {"run", known("command! env: path: projectId: silent token:"), 0},
	"devbox":    {"run", known("c: config: q env-file: env: e:"), 0},
	"nix":       {"develop shell", known("c$ command$ i k: u: ignore-environment impure"), -1},
	"corepack":  {"", known(), 0}, "cross-env": {"", known(), 0}, "cross-env-shell": {"", known(), 0},
	"env-cmd": {"", known("e: f: r: environments: fallback file: no-override rc-file: silent use-shell x"), 0},
}

// launched is what a launcher starts. It isn't ok when that is another of its commands.
func launched(name string, args []string, depth int) (f Found, ok bool) {
	l, ok := launchers[name]
	if !ok {
		return f, false
	}
	words := take(args, l.options, true).words
	if l.commands != "" {
		if len(words) == 0 || !slices.Contains(strings.Fields(l.commands), words[0]) {
			return f, false
		}
		words = words[1:]
	}
	b := take(words, l.options, true)
	if at := slices.IndexFunc(words, func(w string) bool { return w == "--" || w == "-c" || w == "--command" }); l.before < 0 && at >= 0 {
		b = take(words[at:], l.options, true)
	} else if l.before > 0 && len(b.words) > 0 {
		b = take(b.words[1:], l.options, true)
	}
	for _, command := range b.runs {
		f.and(text(command, depth+1))
	}
	words = b.words
	for len(words) > 0 && assignment.MatchString(words[0]) {
		words = words[1:]
	}
	f.and(call(words, depth+1))
	return f, true
}
