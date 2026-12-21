//! Adding and removing rulesets: the repo's own `forever realm` (cmd/forever), on the site's realm list. The realm list
//! is the site repo's (README, "Your realms"), so adding or removing a ruleset is one pull request on the site repo: in a
//! worktree of it at origin/main, `forever realm add|remove -site=<worktree>`, then `forever gitops write
//! -site=<worktree>`, both run by the ForeverDeploy the site vendors (gitops/ForeverDeploy), at the commit it vendors.
//! `propose` makes a change to a repo in a worktree of its own at origin/main and ends it as a pull request; nobody's
//! checkout is touched, and nothing is deployed. versions.rs opens its pull requests the same way.

use crate::run;
use crate::site::Result;
use serde::Deserialize;
use std::path::{Path, PathBuf};

/// The command's package in a checkout, and where it is built to (build/ is ignored, so it never enters a pull request).
const COMMAND: &str = "cmd/forever";
const BINARY: &str = "build/forever";
/// Where a site repo vendors ForeverDeploy (`forever gitops write`).
pub const SUBMODULE: &str = "gitops/ForeverDeploy";

#[derive(Debug, Deserialize)]
pub struct Wish {
    pub group: String,
    pub ruleset: String,
    pub kind: String,
    pub name: String,
    pub source: String,
    pub open: bool,
}

impl Wish {
    pub fn realm(&self) -> String {
        format!("{}/{}", self.group, self.ruleset)
    }

    /// "--name=…": one word each, so that no value can be taken for another option.
    fn args(&self, command: &str) -> Vec<String> {
        let mut args = vec![command.into(), format!("--type={}", self.kind), format!("--name={}", self.name)];
        if !self.source.is_empty() {
            args.push(format!("--from={}", self.source));
        }
        if self.open {
            args.push("--open".into());
        }
        args.extend(["--".into(), self.realm()]);
        args
    }
}

async fn git(dir: &Path, args: &[&str]) -> Result<String> {
    run::output("git", args, Some(dir)).await
}

/// `forever <args>` in the checkout at `dir`: built there first, then run (not `go run`, which adds "exit status 1" to
/// what the command says).
async fn forever(dir: &Path, args: &[String]) -> Result<String> {
    if !dir.join(COMMAND).join("main.go").is_file() {
        return Err("This checkout has no cmd/forever yet: update it first.".into());
    }
    run::output("go", &["build", "-o", BINARY, &format!("./{COMMAND}")], Some(dir)).await?;
    let binary = dir.join(BINARY).display().to_string();
    let args: Vec<&str> = args.iter().map(String::as_str).collect();
    // what it refuses, it says in one sentence: without "… realm failed" before it
    run::output(&binary, &args, Some(dir)).await.map_err(|e| e.split_once("failed: ").map(|(_, said)| said.to_string()).unwrap_or(e))
}

/// `forever realm <args>` in the checkout at `dir`.
async fn script(dir: &Path, args: &[String]) -> Result<String> {
    forever(dir, &[&["realm".to_string()][..], args].concat()).await
}

/// A worktree of `repo` at origin/main, for one change. It is outside every checkout (in the temporary folder), so it
/// never shows in one's status.
struct Scratch {
    repo: PathBuf,
    dir: PathBuf,
}

impl Scratch {
    async fn new(repo: &Path) -> Result<Self> {
        git(repo, &["fetch", "--quiet", "origin", "main"]).await?;
        let time = std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH).unwrap().as_nanos();
        let name = repo.file_name().map(|n| n.to_string_lossy().into_owned()).unwrap_or_default();
        let parent = std::env::temp_dir().join("forever-control");
        std::fs::create_dir_all(&parent).map_err(|e| format!("{}: {e}", parent.display()))?;
        let dir = parent.join(format!("{name}-{time}"));
        git(repo, &["worktree", "add", "--quiet", "--detach", &dir.display().to_string(), "origin/main"]).await?;
        Ok(Self { repo: repo.into(), dir })
    }

    async fn remove(self) {
        let dir = self.dir.display().to_string();
        // git will not remove a worktree with a submodule checked out (a site's gitops/ForeverDeploy): it was made here
        // a moment ago, so delete it, and have git forget it
        if git(&self.repo, &["worktree", "remove", "--force", &dir]).await.is_err() {
            let _ = std::fs::remove_dir_all(&self.dir);
            let _ = git(&self.repo, &["worktree", "prune"]).await;
        }
    }
}

/// `--site=<the site>`: the realm list the command reads is the site's (README, "Your realms").
fn site_arg() -> Result<String> {
    Ok(format!("--site={}", crate::site::site_dir()?.display()))
}

/// What adding it would choose: id, port, databases, and whether the cluster has room. Reads the site's realm list.
pub async fn plan(repo: &Path, context: &str, wish: &Wish) -> Result<serde_json::Value> {
    let site = site_arg()?;
    let scratch = Scratch::new(repo).await?;
    let mut args = wish.args("plan");
    args.insert(1, format!("--context={context}"));
    args.insert(1, site);
    let answer = script(&scratch.dir, &args).await;
    scratch.remove().await;
    serde_json::from_str(&answer?).map_err(|e| e.to_string())
}

/// The site repo: SITE_DIR, as the Makefile finds it. A change to it is a pull request, so it must be a clone.
pub fn site_repo() -> Result<PathBuf> {
    let site = crate::site::site_dir()?;
    if !site.join(".git").exists() {
        return Err(format!("{} is not a git repository: the realm list is changed with a pull request on your site repo.", site.display()));
    }
    Ok(site)
}

/// The ForeverDeploy the site worktree `site` vendors, checked out: its commands are what the site deploys.
async fn vendored(site: &Path) -> Result<PathBuf> {
    git(site, &["submodule", "update", "--quiet", "--init", SUBMODULE]).await?;
    let tree = site.join(SUBMODULE);
    if !tree.join(COMMAND).join("main.go").is_file() {
        return Err(format!("The site vendors a ForeverDeploy without cmd/forever ({SUBMODULE}): run make gitops first."));
    }
    Ok(tree)
}

/// `forever gitops write` on the site worktree `site`, at the commit it already vendors: the pull request changes what
/// follows from the realm list, never which ForeverDeploy the site deploys.
async fn gitops_write(site: &Path, tree: &Path) -> Result<()> {
    let commit = git(tree, &["rev-parse", "HEAD"]).await?;
    let args = ["gitops".into(), "write".into(), format!("--site={}", site.display()), format!("--ref={}", commit.trim())];
    forever(tree, &args).await.map(|_| ())
}

/// Has `edit` change a worktree of the site repo at `site` (given the worktree and the ForeverDeploy it vendors), then
/// writes its gitops/ and opens that as one pull request on the site repo; returns its address.
pub async fn propose_site(
    site: &Path,
    branch: &str,
    title: &str,
    body: &str,
    edit: impl AsyncFnOnce(&Path, &Path) -> Result<()>,
) -> Result<String> {
    propose(site, branch, title, body, async move |dir: &Path| {
        let tree = vendored(dir).await?;
        edit(dir, &tree).await?;
        gitops_write(dir, &tree).await
    })
    .await
}

fn add_body(wish: &Wish) -> String {
    let realm = wish.realm();
    let seen = if wish.open { "every player" } else { "administrators only" };
    format!(
        "Adds the ruleset `{realm}` (\"{}\", {}), seen by {seen}, to the realm list. Made by Forever Control with \
         `forever realm add` and `forever gitops write`.\n\n\
         After the merge: pull this repo where your site is, create its databases (Realms), then deploy `{}` (its port) \
         and `{realm}`.",
        wish.name, wish.kind, wish.group
    )
}

async fn add_in(site: &Path, wish: &Wish) -> Result<String> {
    let realm = wish.realm();
    let branch = format!("realm-add-{}-{}", wish.group, wish.ruleset);
    propose_site(site, &branch, &format!("realms: add {realm}"), &add_body(wish), async |dir: &Path, tree: &Path| {
        let mut args = wish.args("add");
        args.insert(1, format!("--site={}", dir.display()));
        script(tree, &args).await.map(|_| ())
    })
    .await
}

async fn remove_in(site: &Path, realm: &str) -> Result<String> {
    let body = format!(
        "Removes the ruleset `{realm}` from the realm list. Made by Forever Control with `forever realm remove` and \
         `forever gitops write`.\n\n\
         This stops nothing by itself. After the merge: pull this repo where your site is, deploy the group (its port \
         closes), then delete the realm from the cluster (Realms). Its databases, with the characters, stay."
    );
    let branch = format!("realm-remove-{}", realm.replace('/', "-"));
    propose_site(site, &branch, &format!("realms: remove {realm}"), &body, async |dir: &Path, tree: &Path| {
        let args = ["remove".into(), format!("--site={}", dir.display()), "--".into(), realm.to_string()];
        script(tree, &args).await?;
        // its Argo CD app's overlay, which gitops write leaves for a person to delete (its application goes with
        // argocd.yaml)
        let app = dir.join("gitops").join("apps").join(realm.replace('/', "-"));
        if app.is_dir() {
            std::fs::remove_dir_all(&app).map_err(|e| format!("{}: {e}", app.display()))?;
        }
        Ok(())
    })
    .await
}

/// Adds a ruleset with a pull request on the site repo.
pub async fn add(wish: &Wish) -> Result<String> {
    add_in(&site_repo()?, wish).await
}

/// Removes a ruleset with a pull request on the site repo.
pub async fn remove(realm: &str) -> Result<String> {
    remove_in(&site_repo()?, realm).await
}

/// Has `edit` change a worktree at origin/main and opens that as a pull request; returns its address.
pub async fn propose(repo: &Path, branch: &str, title: &str, body: &str, edit: impl AsyncFnOnce(&Path) -> Result<()>) -> Result<String> {
    let scratch = Scratch::new(repo).await?;
    let made = async {
        let dir = &scratch.dir;
        edit(dir).await?;
        git(dir, &["switch", "--quiet", "-c", branch]).await?;
        let pushed = async {
            git(dir, &["add", "-A"]).await?;
            git(dir, &["commit", "--quiet", "-m", title, "-m", body]).await?;
            git(dir, &["push", "--quiet", "origin", &format!("HEAD:refs/heads/{branch}")]).await?;
            let said = run::output("gh", &["pr", "create", "--base", "main", "--head", branch, "--title", title, "--body", body], Some(dir)).await?;
            address(&said).ok_or_else(|| format!("The branch {branch} was pushed, but gh gave no pull request address: {said}"))
        }
        .await;
        // the branch is on the remote now, or is not worth keeping: it was made a moment ago, here
        let _ = git(dir, &["switch", "--quiet", "--detach"]).await;
        let _ = git(dir, &["branch", "--quiet", "-D", branch]).await;
        pushed
    }
    .await;
    scratch.remove().await;
    made
}

fn address(said: &str) -> Option<String> {
    said.split_whitespace().find(|w| w.starts_with("https://github.com/") && w.contains("/pull/")).map(String::from)
}

/// `databases` or `retire`, in a cluster, from the checkout deploys run from, with the site's realm list.
pub async fn in_cluster(repo: &Path, context: &str, command: &str, realm: &str) -> Result<String> {
    script(repo, &[command.into(), site_arg()?, format!("--context={context}"), "--".into(), realm.into()]).await
}

/// Brings a clean checkout of main up to date.
pub async fn update(repo: &Path) -> Result<()> {
    if git(repo, &["rev-parse", "--abbrev-ref", "HEAD"]).await?.trim() != "main" {
        return Err("This checkout is not on main.".into());
    }
    git(repo, &["pull", "--quiet", "--ff-only", "origin", "main"]).await.map(|_| ())
}

#[cfg(test)]
pub mod tests {
    use super::*;

    fn wish(name: &str) -> Wish {
        Wish { group: "live".into(), ruleset: "pvp".into(), kind: "pvp".into(), name: name.into(), source: String::new(), open: false }
    }

    #[test]
    fn no_value_becomes_an_option() {
        let args = wish("--open").args("add");
        assert_eq!(args, ["add", "--type=pvp", "--name=--open", "--", "live/pvp"]);
    }

    #[test]
    fn the_pull_requests_address() {
        assert_eq!(address("hint: see https://docs.github.com/x\nhttps://github.com/a/b/pull/7\n").as_deref(), Some("https://github.com/a/b/pull/7"));
        assert_eq!(address("no"), None);
    }

    /// A repository at `dir/name` with `files`, committed and pushed to a bare origin `dir/name.git`; commits there need no
    /// key and run no hooks.
    pub async fn repo_with(dir: &Path, name: &str, files: &[(&str, &str)]) -> PathBuf {
        let repo = dir.join(name);
        git(dir, &["init", "-q", "--bare", "-b", "main", &format!("{name}.git")]).await.unwrap();
        git(dir, &["clone", "-q", &format!("{name}.git"), name]).await.unwrap();
        for (k, v) in [("user.name", "t"), ("user.email", "t@t"), ("commit.gpgsign", "false"), ("core.hooksPath", "/dev/null")] {
            git(&repo, &["config", k, v]).await.unwrap();
        }
        for (path, text) in files {
            let path = repo.join(path);
            std::fs::create_dir_all(path.parent().unwrap()).unwrap();
            std::fs::write(path, text).unwrap();
        }
        git(&repo, &["add", "-A"]).await.unwrap();
        git(&repo, &["commit", "-qm", "x"]).await.unwrap();
        git(&repo, &["push", "-q", "origin", "HEAD:main"]).await.unwrap();
        repo
    }

    /// A stand-in for cmd/forever: `realm add|remove --site=S -- G/R` makes or deletes S/realms/G/R/realm.env (and
    /// refuses a name of "No"), `gitops write --site=S --ref=C` writes S/gitops/bases/written with C. It says its
    /// arguments on stdout.
    pub const STANDIN: &str = r#"package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	args := os.Args[1:]
	site, ref := "", ""
	for _, a := range args {
		if v, ok := strings.CutPrefix(a, "--site="); ok {
			site = v
		}
		if v, ok := strings.CutPrefix(a, "--ref="); ok {
			ref = v
		}
		if a == "--name=No" {
			fmt.Fprintln(os.Stderr, "No room for it.")
			os.Exit(1)
		}
	}
	realm := filepath.Join(site, "realms", args[len(args)-1])
	switch args[0] + " " + args[1] {
	case "realm add":
		_ = os.MkdirAll(realm, 0o755)
		_ = os.WriteFile(filepath.Join(realm, "realm.env"), []byte("REALM_NAME=x\n"), 0o644)
	case "realm remove":
		_ = os.RemoveAll(realm)
	case "gitops write":
		_ = os.MkdirAll(filepath.Join(site, "gitops", "bases"), 0o755)
		_ = os.WriteFile(filepath.Join(site, "gitops", "bases", "written"), []byte(ref+"\n"), 0o644)
	}
	fmt.Println(strings.Join(args, " "))
}
"#;

    /// A site repo whose gitops/ForeverDeploy is a stand-in ForeverDeploy (STANDIN), each with a bare origin in `dir`.
    /// Returns the site checkout and the vendored commit.
    pub async fn site_with_standin(dir: &Path) -> (PathBuf, String) {
        // the stand-in's origin is a path: let git clone a submodule from one, in this test process only
        std::env::set_var("GIT_CONFIG_COUNT", "1");
        std::env::set_var("GIT_CONFIG_KEY_0", "protocol.file.allow");
        std::env::set_var("GIT_CONFIG_VALUE_0", "always");
        let deploy = repo_with(dir, "deploy", &[
            ("go.mod", "module example.com/standin\n\ngo 1.22\n"),
            (&format!("{COMMAND}/main.go"), STANDIN),
            (".gitignore", "build/\n"),
        ])
        .await;
        let commit = git(&deploy, &["rev-parse", "HEAD"]).await.unwrap().trim().to_string();
        let site = repo_with(dir, "site", &[
            ("realms/live/normal/realm.env", "REALM_NAME=Forever\n"),
            ("gitops/apps/live-normal/kustomization.yaml", "resources: []\n"),
            ("realms/live/normal/versions.env", "WORLDSERVER_TAG=v0.2.0\nWORLDSERVER_INIT_TAG=v0.2.0\nBOT_BRIDGE_TAG=v0.2.0\n"),
        ])
        .await;
        git(&site, &["submodule", "add", "-q", &dir.join("deploy.git").display().to_string(), SUBMODULE]).await.unwrap();
        git(&site, &["commit", "-qm", "vendor"]).await.unwrap();
        git(&site, &["push", "-q", "origin", "HEAD:main"]).await.unwrap();
        (site, commit)
    }

    /// What the bare origin `dir/<name>.git` has at `branch`, file by file.
    pub async fn pushed(dir: &Path, name: &str, branch: &str) -> String {
        git(&dir.join(format!("{name}.git")), &["ls-tree", "-r", branch]).await.unwrap_or_default()
    }

    /// With a bare repository as origin: a refused change leaves no worktree or branch and pushes nothing. The checkout's
    /// command is a stand-in that leaves a file behind, then refuses.
    #[tokio::test]
    async fn a_refused_change_leaves_nothing_behind() {
        let dir = tempfile::tempdir().unwrap();
        let (site, _) = site_with_standin(dir.path()).await;
        let made = add_in(&site, &wish("No")).await;
        assert_eq!(made.unwrap_err(), "No room for it.");
        assert_eq!(git(&site, &["worktree", "list"]).await.unwrap().lines().count(), 1);
        assert_eq!(git(&site, &["status", "--porcelain"]).await.unwrap(), "");
        assert!(!git(&site, &["branch", "-a"]).await.unwrap().contains("realm-add"));
        assert!(!git(&dir.path().join("site.git"), &["branch"]).await.unwrap().contains("realm-add"));
    }

    /// Adding and removing a ruleset is one branch on the site repo: the realm list changed by `forever realm` and
    /// gitops/ written by `forever gitops write` at the commit the site vendors, which stays. gh cannot open a pull
    /// request on a bare repository, so the branch is what is checked; the worktree is gone either way.
    #[tokio::test]
    async fn adding_and_removing_change_the_site() {
        let dir = tempfile::tempdir().unwrap();
        let (site, vendored) = site_with_standin(dir.path()).await;
        let gitlink = |tree: &str| tree.lines().find(|l| l.ends_with(SUBMODULE)).map(String::from);
        let before = gitlink(&pushed(dir.path(), "site", "main").await);

        let said = add_in(&site, &wish("PvP")).await.unwrap_err();
        assert!(said.starts_with("gh pr failed") || said.starts_with("gh:"), "{said}");
        let added = pushed(dir.path(), "site", "realm-add-live-pvp").await;
        assert!(added.contains("\trealms/live/pvp/realm.env") && added.contains("\tgitops/bases/written"), "{added}");
        assert_eq!(gitlink(&added), before, "the vendored ForeverDeploy stays");
        let written = git(&dir.path().join("site.git"), &["show", "realm-add-live-pvp:gitops/bases/written"]).await.unwrap();
        assert_eq!(written.trim(), vendored);
        let log = git(&dir.path().join("site.git"), &["log", "-1", "--format=%s%n%b", "realm-add-live-pvp"]).await.unwrap();
        assert!(log.starts_with("realms: add live/pvp\n") && log.contains("administrators only"), "{log}");

        let said = remove_in(&site, "live/normal").await.unwrap_err();
        assert!(said.starts_with("gh pr failed") || said.starts_with("gh:"), "{said}");
        let removed = pushed(dir.path(), "site", "realm-remove-live-normal").await;
        assert!(!removed.contains("realms/live/normal") && !removed.contains("apps/live-normal") && removed.contains("\tgitops/bases/written"), "{removed}");

        assert_eq!(git(&site, &["worktree", "list"]).await.unwrap().lines().count(), 1);
        assert_eq!(git(&site, &["status", "--porcelain"]).await.unwrap(), "");
        assert!(!git(&site, &["branch"]).await.unwrap().contains("realm-"), "no local branch is left");
    }

    /// A site that is not a git repository is refused before anything is made.
    #[test]
    fn the_site_must_be_a_repository() {
        let dir = tempfile::tempdir().unwrap();
        std::env::set_var("SITE_DIR", dir.path());
        let said = site_repo().unwrap_err();
        std::env::remove_var("SITE_DIR");
        assert!(said.contains("not a git repository"), "{said}");
    }

    /// The whole flow on a copy of a real site and the real command, with a bare origin and a stand-in gh first on PATH
    /// (never a real origin or gh): remove REALM_GROUP/rp, merge that (the bare origin's main moves to its branch), then
    /// add it back as REALM_GROUP/test.
    /// SITE_COPY=<clone whose origin is a bare repo> REALM_GROUP=<group> PATH=<stand-in gh>:$PATH cargo test -- --ignored real_site
    #[tokio::test]
    #[ignore]
    async fn real_site() {
        let site = PathBuf::from(std::env::var("SITE_COPY").unwrap());
        let origin = git(&site, &["remote", "get-url", "origin"]).await.unwrap();
        assert!(!origin.starts_with("https://") && !origin.starts_with("git@"), "never a real origin: {origin}");
        let group = std::env::var("REALM_GROUP").unwrap();
        println!("{}", remove_in(&site, &format!("{group}/rp")).await.unwrap());
        git(&site, &["fetch", "-q", "origin"]).await.unwrap();
        git(&site, &["push", "-q", "origin", &format!("origin/realm-remove-{group}-rp:refs/heads/main")]).await.unwrap();
        let wish = Wish { group, ruleset: "test".into(), kind: "rp".into(), name: "Test".into(), source: String::new(), open: false };
        println!("{}", add_in(&site, &wish).await.unwrap());
        assert_eq!(git(&site, &["worktree", "list"]).await.unwrap().lines().count(), 1);
    }
}
