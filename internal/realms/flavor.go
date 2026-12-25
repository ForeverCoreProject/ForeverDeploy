package realms

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/ForeverCoreProject/ForeverDeploy/internal/repo"
)

// Central is the flavor a realm runs when its realm.env names none.
const Central = "forever"

// The login servers a flavor may have.
const (
	Bnetserver = "bnetserver"
	Authserver = "authserver"
)

// Flavor is how a flavor is deployed: flavors/<name>/deploy.env, and the image named in its versions.env.
type Flavor struct {
	Name string
	// Upstream is where its server comes from, for the comments.
	Upstream string
	// LoginServer is bnetserver or authserver.
	LoginServer string
	// Image is its server image's ECR repository (SERVER_IMAGE in versions.env).
	Image string
	// LoginImage is its login server's image (LOGIN_IMAGE in versions.env; Image when it has none: an upstream
	// flavor's one image runs both).
	LoginImage string
	// DataPrefix is the data bucket's prefix its game data is uploaded under.
	DataPrefix string
	// LoginTag is its login server's image tag (BNETSERVER_TAG or AUTHSERVER_TAG in versions.env); "" when not built.
	LoginTag string
	// LoginPorts are its login server's ports: name and number, in order.
	LoginPorts [][2]string
	// CentralLogin says its login is the central login (k8s/login), not one in each of its realm groups.
	CentralLogin bool
	// Bots says its world server runs the playerbots and the bot-bridge sidecar.
	Bots bool
}

// centralDefault is flavor forever where its deploy.env is not there: flavors/forever/deploy.env's own values.
var centralDefault = Flavor{
	Name: Central, Upstream: "ForeverCoreProject/ForeverCore@main", LoginServer: Bnetserver, Image: "forever-worldserver",
	LoginImage: "forever-bnetserver",
	DataPrefix: "data", LoginPorts: [][2]string{{"bnet", "1119"}, {"login", "8081"}}, CentralLogin: true, Bots: true,
}

var (
	flavorName = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	prefixName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)
)

func port(name, text string) (string, error) {
	n, err := strconv.Atoi(text)
	if err != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("%s=%s is not a TCP port", name, text)
	}
	return text, nil
}

// ReadFlavor reads the flavor name from the checkout at root.
//
//nolint:gocyclo // one check per key, in the order the file has them
func ReadFlavor(root, name string) (Flavor, error) {
	if !flavorName.MatchString(name) {
		return Flavor{}, fmt.Errorf("FLAVOR=%s is not a flavor's name", name)
	}
	dir := filepath.Join(root, "flavors", name)
	path := filepath.Join(dir, "deploy.env")
	if _, err := os.Stat(path); err != nil {
		if name == Central {
			// a checkout from before flavors said how they are deployed (a site repo's submodule pinned to one): forever
			// is what it always was
			return centralDefault, nil
		}
		return Flavor{}, fmt.Errorf("flavor %s has no %s: every flavor says how it is deployed there", name,
			filepath.Join("flavors", name, "deploy.env"))
	}
	d, err := repo.ReadEnv(path)
	if err != nil {
		return Flavor{}, err
	}
	v, err := repo.ReadEnv(filepath.Join(dir, "versions.env"))
	if err != nil {
		return Flavor{}, err
	}
	f := Flavor{
		Name: name, Upstream: d["UPSTREAM"], LoginServer: d["LOGIN_SERVER"], Image: v["SERVER_IMAGE"],
		DataPrefix: d["DATA_PREFIX"],
	}
	bad := func(format string, args ...any) (Flavor, error) {
		return Flavor{}, fmt.Errorf("flavor %s: %s", name, fmt.Sprintf(format, args...))
	}
	switch d["LOGIN"] {
	case "central":
		f.CentralLogin = true
	case "group":
	default:
		return bad("LOGIN=%s in deploy.env is neither central nor group", d["LOGIN"])
	}
	switch d["BOTS"] {
	case "1":
		f.Bots = true
	case "0":
	default:
		return bad("BOTS=%s in deploy.env is neither 1 nor 0", d["BOTS"])
	}
	if f.Bots != f.CentralLogin {
		// the bots' chat model and their sidecar's settings are the central login's realm's (k8s/bots)
		return bad("only the central login's flavor (LOGIN=central) has bots (BOTS=1)")
	}
	login, err := port("LOGIN_PORT", d["LOGIN_PORT"])
	if err != nil {
		return bad("%v", err)
	}
	switch f.LoginServer {
	case Bnetserver:
		rest, err := port("LOGIN_REST_PORT", d["LOGIN_REST_PORT"])
		if err != nil {
			return bad("%v", err)
		}
		f.LoginPorts = [][2]string{{"bnet", login}, {"login", rest}}
	case Authserver:
		f.LoginPorts = [][2]string{{"auth", login}}
	default:
		return bad("LOGIN_SERVER=%s in deploy.env is neither %s nor %s", f.LoginServer, Bnetserver, Authserver)
	}
	if !prefixName.MatchString(f.DataPrefix) {
		return bad("DATA_PREFIX=%s in deploy.env is not a bucket prefix", f.DataPrefix)
	}
	f.LoginTag = v[tagKey(f.LoginServer)]
	if !flavorName.MatchString(f.Image) {
		return bad("SERVER_IMAGE=%s in versions.env is not an ECR repository name", f.Image)
	}
	f.LoginImage = v["LOGIN_IMAGE"]
	if f.LoginImage == "" {
		f.LoginImage = f.Image
	}
	if !flavorName.MatchString(f.LoginImage) {
		return bad("LOGIN_IMAGE=%s in versions.env is not an ECR repository name", f.LoginImage)
	}
	return f, nil
}

// flavorOf is the flavor a realm runs.
func flavorOf(r Realm) string {
	if f, ok := r.Settings["FLAVOR"]; ok {
		return f
	}
	return Central
}

// tagKey is the versions.env key of a login server's image tag.
func tagKey(server string) string { return strings.ToUpper(server) + "_TAG" }

// flavorGroupTexts are the files of a realm group whose flavor runs its own login (LOGIN=group): the central login's
// group files, plus the flavor's login server (login.yaml), its ports on the group's game NLB, and its own game data.
//
//nolint:funlen // template text, which reads best whole
func flavorGroupTexts(group string, realms []Realm, f Flavor, out, root string) map[string]string {
	texts := groupFileTexts(group, realms, out, root)
	here := filepath.Join(out, group)
	first := realms[0]
	server := f.LoginServer
	ports := make([]string, 0, len(f.LoginPorts)+len(realms))
	containerPorts := make([]string, 0, len(f.LoginPorts))
	env := make([]string, 0, len(f.LoginPorts))
	for i, p := range f.LoginPorts {
		ports = append(ports, fmt.Sprintf("    - { name: %s, port: %s, targetPort: %s, protocol: TCP }\n", p[0], p[1], p[0]))
		containerPorts = append(containerPorts, fmt.Sprintf("            - { containerPort: %s, name: %s }\n", p[1], p[0]))
		key := "LOGIN_PORT"
		if i == 1 {
			key = "LOGIN_REST_PORT"
		}
		env = append(env, fmt.Sprintf("            - { name: %s, value: %q }\n", key, p[1]))
	}
	for _, r := range realms {
		ports = append(ports, fmt.Sprintf("    - { name: %s, port: %s, targetPort: world-%s, protocol: TCP }\n",
			r.Ruleset, r.Settings["WORLD_PORT"], r.Ruleset))
	}
	// bnetserver's TLS certificate: the site's own (forever-certs, which the launcher trusts) where the group has a copy,
	// else the self-signed one upstream ships in the image (the entrypoint picks)
	certMount, certVolume := "", ""
	if server == Bnetserver {
		certMount = "            - { name: certs, mountPath: /opt/trinitycore/certs, readOnly: true }\n"
		certVolume = "        - name: certs\n          secret: { secretName: forever-certs, optional: true }\n"
	}
	address := "SITE_" + strings.ReplaceAll(strings.ToUpper(group), "-", "_") + "_ADDRESS"
	k := texts["kustomization.yaml"]
	k = strings.Replace(k, "\nresources:\n", "\n# Flavor "+f.Name+" ("+f.Upstream+"): its own login server ("+server+
		", login.yaml) and game data (the bucket's "+f.DataPrefix+"/), flavors/"+f.Name+"/deploy.env.\nresources:\n", 1)
	k = strings.Replace(k, "  - rbac.yaml\n", "  - rbac.yaml\n  - login.yaml\n", 1)
	k = strings.Replace(k, "    envs: ["+rel(filepath.Join(root, "versions.env"), here)+"]\n",
		"    envs: ["+rel(filepath.Join(root, "versions.env"), here)+", "+
			rel(filepath.Join(root, "flavors", f.Name, "versions.env"), here)+"]\n", 1)
	k += `  - source: { kind: ConfigMap, name: versions, fieldPath: data.` + tagKey(server) + ` }
    targets:
      - select: { kind: Deployment, name: ` + server + ` }
        fieldPaths: ["spec.template.spec.containers.[name=` + server + `].image"]
        options: { delimiter: ":", index: 1 }
patches:
  # the flavor's own game data: its prefix in the data bucket (DATA_PREFIX in flavors/` + f.Name + `/deploy.env)
  - patch: |-
      apiVersion: batch/v1
      kind: Job
      metadata: { name: game-data-sync }
      spec:
        template:
          spec:
            containers:
              - name: sync
                env:
                  - { name: DATA_PREFIX, value: ` + f.DataPrefix + ` }
# the login server is not game data: a transformer, because it runs after the labels above (a patch runs before)
transformers:
  - |-
    apiVersion: builtin
    kind: PatchTransformer
    metadata: { name: login-component }
    target: { kind: Deployment, name: ` + server + ` }
    patch: |-
      - op: replace
        path: /metadata/labels/app.kubernetes.io~1component
        value: login
      - op: replace
        path: /spec/template/metadata/labels/app.kubernetes.io~1component
        value: login
`
	texts["kustomization.yaml"] = k
	texts["game-lb.yaml"] = Header + `# The ports of ` + group + ` on this group's own internet-facing NLB: its login server's (` + server + `, flavor
# ` + f.Name + `) and one world port per realm. Each port reaches only the pods that carry its name: the login's on the
# login server, world-<ruleset> on that realm's world server. Its address is ` + address + `, the realms' PUBLIC_ADDRESS,
# which is also the address the flavor's client logs in to.
apiVersion: v1
kind: Service
metadata:
  name: game
  annotations:
    service.beta.kubernetes.io/aws-load-balancer-type: external
    service.beta.kubernetes.io/aws-load-balancer-scheme: internet-facing
    service.beta.kubernetes.io/aws-load-balancer-nlb-target-type: ip
    service.beta.kubernetes.io/aws-load-balancer-name: ` + group + `
    service.beta.kubernetes.io/aws-load-balancer-target-group-attributes: preserve_client_ip.enabled=true
    service.beta.kubernetes.io/aws-load-balancer-attributes: load_balancing.cross_zone.enabled=true
spec:
  type: LoadBalancer
  loadBalancerClass: service.k8s.aws/nlb
  # the login server and the world servers (k8s/world/upstream)
  selector: { forever.game/public: "true" }
  ports:
` + strings.Join(
		ports,
		"",
	)
	texts["login.yaml"] = Header + `# ` + group + `'s login server: flavor ` + f.Name + `'s ` + server + ` (` + f.Upstream + `), on the flavor's own auth database
# (AUTH_DB, flavors/` + f.Name + `/flavor.env), with the settings of the group's first realm, ` + group + `/` + first.Ruleset + `.
# Players reach it through the group's game NLB (game-lb.yaml) at the realms' address.
apiVersion: apps/v1
kind: Deployment
metadata: { name: ` + server + ` }
spec:
  replicas: 1
  strategy: { type: Recreate }
  selector: { matchLabels: { app: ` + server + ` } }
  template:
    metadata:
      labels: { app: ` + server + `, forever.game/public: "true" }
    spec:
      containers:
        - name: ` + server + `
          image: SITE_REGISTRY/` + f.LoginImage + `:from-versions-env
          imagePullPolicy: IfNotPresent
          args: ["` + server + `"]
          envFrom: [{ configMapRef: { name: forever-env-` + first.Ruleset + ` } }]
          env:
` + strings.Join(
		env,
		"",
	) + `            - name: DB_PASSWORD
              valueFrom: { secretKeyRef: { name: forever-secrets, key: DB_PASSWORD } }
          ports:
` + strings.Join(
		containerPorts,
		"",
	) + `          resources:
            requests: { cpu: 100m, memory: 128Mi }
            limits: { memory: 512Mi }
          volumeMounts:
            - { name: logs, mountPath: /opt/trinitycore/logs }
` + certMount + `      volumes:
        - { name: logs, emptyDir: {} }
` + certVolume
	return texts
}
