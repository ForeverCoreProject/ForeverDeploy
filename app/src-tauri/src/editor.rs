//! Adding and removing rulesets: the repo's own `forever realm` (cmd/forever), on the site's realm list. The realm list
//! is in the site repo now (ForeverDeploy #42): plan and the cluster steps run here, and adding or removing says how to
//! do it in a terminal until this opens the site repo's pull request. `propose` makes a change to the repo in a worktree
//! of its own at origin/main and ends it as a pull request; nobody's checkout is touched, and nothing is deployed.
//! versions.rs opens its pull requests that way.

use crate::run;
use crate::site::Result;
use serde::Deserialize;
use std::path::{Path, PathBuf};

/// The command's package in a checkout, and where it is built to (build/ is ignored, so it never enters a pull request).
const COMMAND: &str = "cmd/forever";
const BINARY: &str = "build/forever";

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

/// `forever realm <args>` in the checkout at `dir`: built there first, then run (not `go run`, which adds "exit status 1"
/// to what the command says).
async fn script(dir: &Path, args: &[String]) -> Result<String> {
    if !dir.join(COMMAND).join("main.go").is_file() {
        return Err("This checkout has no cmd/forever yet: update it first.".into());
    }
    run::output("go", &["build", "-o", BINARY, &format!("./{COMMAND}")], Some(dir)).await?;
    let binary = dir.join(BINARY).display().to_string();
    let args: Vec<&str> = std::iter::once("realm").chain(args.iter().map(String::as_str)).collect();
    // what it refuses, it says in one sentence: without "… realm failed" before it
    run::output(&binary, &args, Some(dir)).await.map_err(|e| e.split_once("failed: ").map(|(_, said)| said.to_string()).unwrap_or(e))
}

/// A worktree of `repo` at origin/main, for one change.
struct Scratch {
    repo: PathBuf,
    dir: PathBuf,
}

impl Scratch {
    async fn new(repo: &Path) -> Result<Self> {
        git(repo, &["fetch", "--quiet", "origin", "main"]).await?;
        let time = std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH).unwrap().as_millis();
        let dir = repo.join("build").join(format!("realm-editor-{time}"));
        git(repo, &["worktree", "add", "--quiet", "--detach", &dir.display().to_string(), "origin/main"]).await?;
        Ok(Self { repo: repo.into(), dir })
    }

    async fn remove(self) {
        let _ = git(&self.repo, &["worktree", "remove", "--force", &self.dir.display().to_string()]).await;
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

/// The realm list moved to the site repo (ForeverDeploy #42): a ruleset is added or removed with a pull request there,
/// which this app does not open yet. Until it does, it says how instead of opening one on ForeverDeploy.
fn in_the_site(verb: &str, args: &str) -> Result<String> {
    Err(format!(
        "Rulesets are now {verb} in your site repo's realm list, and Forever Control cannot open that pull request yet. In a \
         terminal, in this checkout: go run ./cmd/forever realm {args}, then commit the site repo, open its pull request, \
         and run make gitops."
    ))
}

pub async fn add(_repo: &Path, wish: &Wish) -> Result<String> {
    let realm = wish.realm();
    let open = if wish.open { " --open" } else { "" };
    in_the_site("added", &format!("add --type={} --name=\"{}\"{open} {realm}", wish.kind, wish.name))
}

pub async fn remove(_repo: &Path, realm: &str) -> Result<String> {
    in_the_site("removed", &format!("remove {realm}"))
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
mod tests {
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

    /// With a bare repository as origin: a refused change leaves no worktree or branch and pushes nothing. The checkout's
    /// command is a stand-in that leaves a file behind, then refuses.
    #[tokio::test]
    async fn a_refused_change_leaves_nothing_behind() {
        let dir = tempfile::tempdir().unwrap();
        let (origin, repo) = (dir.path().join("origin"), dir.path().join("repo"));
        git(dir.path(), &["init", "-q", "--bare", "-b", "main", "origin"]).await.unwrap();
        git(dir.path(), &["clone", "-q", "origin", "repo"]).await.unwrap();
        std::fs::create_dir_all(repo.join(COMMAND)).unwrap();
        std::fs::write(repo.join("go.mod"), "module example.com/standin\n\ngo 1.22\n").unwrap();
        std::fs::write(
            repo.join(COMMAND).join("main.go"),
            "package main\n\nimport (\n\t\"fmt\"\n\t\"os\"\n)\n\nfunc main() {\n\t_ = os.WriteFile(\"realms\", nil, 0o644)\n\tfmt.Fprintln(os.Stderr, \"No room for it.\")\n\tos.Exit(1)\n}\n",
        )
        .unwrap();
        std::fs::write(repo.join(".gitignore"), "build/\n").unwrap();
        git(&repo, &["add", "-A"]).await.unwrap();
        let identity = ["-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"];
        git(&repo, &[&identity[..], &["commit", "-qm", "x"]].concat()).await.unwrap();
        git(&repo, &["push", "-q", "origin", "HEAD:main"]).await.unwrap();
        let w = wish("PvP");
        let made = propose(&repo, "realm-add-live-pvp", "t", "b", async |dir: &Path| script(dir, &w.args("add")).await.map(|_| ())).await;
        assert_eq!(made.unwrap_err(), "No room for it.");
        assert_eq!(git(&repo, &["worktree", "list"]).await.unwrap().lines().count(), 1);
        assert_eq!(git(&repo, &["status", "--porcelain"]).await.unwrap(), "");
        assert!(!git(&repo, &["branch", "-a"]).await.unwrap().contains("realm-add"));
        assert!(!git(&origin, &["branch"]).await.unwrap().contains("realm-add"));
    }

    /// Until it opens the site repo's pull request, adding and removing say how to do it by hand and change nothing.
    #[tokio::test]
    async fn adding_and_removing_point_at_the_site() {
        let dir = tempfile::tempdir().unwrap();
        let said = add(dir.path(), &wish("PvP")).await.unwrap_err();
        assert!(said.contains("site repo") && said.contains("realm add --type=pvp --name=\"PvP\" live/pvp"), "{said}");
        let said = remove(dir.path(), "live/pvp").await.unwrap_err();
        assert!(said.contains("realm remove live/pvp"), "{said}");
        assert_eq!(std::fs::read_dir(dir.path()).unwrap().count(), 0);
    }

    /// A plan, on a clone with the realm groups' layout whose origin is a scratch repository, with the site of
    /// SITE_DIR: REALM_EDITOR_REPO=<clone> SITE_DIR=<site> cargo test -- --ignored plans
    #[tokio::test]
    #[ignore]
    async fn plans() {
        let repo = PathBuf::from(std::env::var("REALM_EDITOR_REPO").unwrap());
        assert!(!git(&repo, &["remote", "get-url", "origin"]).await.unwrap().contains("github.com"), "never a real origin");
        let before = git(&repo, &["rev-parse", "HEAD"]).await.unwrap();
        let wish = Wish { group: "wow-forever-ptr".into(), ruleset: "pvp".into(), kind: "pvp".into(), name: "PTR PvP".into(), source: "normal".into(), open: false };
        println!("{}", plan(&repo, crate::site::LOCAL, &wish).await.unwrap());
        assert_eq!(git(&repo, &["rev-parse", "HEAD"]).await.unwrap(), before);
        assert_eq!(git(&repo, &["worktree", "list"]).await.unwrap().lines().count(), 1);
    }
}
