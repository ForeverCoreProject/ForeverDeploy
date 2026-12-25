//! Versions: what origin/main pins, what is released, and a pull request that moves one to the other. Going back to an
//! older release is the same change. Nothing is deployed here.
//!
//! A realm's versions are the site's (`realms/<group>/<ruleset>/versions.env` in the site repo, README "Your realms"):
//! moving them is a pull request on the site repo, with its gitops/ written again (editor::propose_site). The login's
//! (`flavors/*/versions.env`), the website's and the launcher's are this repo's, and a pull request here.

use crate::site::{parse_env, Result};
use crate::{editor, run};
use serde::{Deserialize, Serialize};
use std::collections::BTreeMap;
use std::path::{Path, PathBuf};

/// The world server's (forever-worldserver), and an upstream flavor's login.
const CORE: &str = "ForeverCore";
/// The forever flavor's login server (forever-bnetserver), on its own versions.
const BNET: &str = "ForeverBnetServer";
/// The bot bridge (forever-bot-bridge), on its own versions.
const BRIDGE: &str = "BotBridge";
const LAUNCHER: &str = "ForeverLauncher";

/// Something with a version of its own.
#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct Part {
    /// "web", "launcher", "login:<flavor>", "world:<REALM>" or "bridge:<REALM>"
    pub id: String,
    pub title: String,
    /// The repository whose releases it runs.
    pub source: &'static str,
    pub version: String,
    #[serde(skip)]
    file: String,
    #[serde(skip)]
    keys: &'static [&'static str],
    /// The images a release of it needs in the registry.
    #[serde(skip)]
    images: Vec<String>,
}

impl Part {
    /// Its file is the site repo's: a realm's versions.env.
    fn in_site(&self) -> bool {
        self.file.starts_with("realms/")
    }
}

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct Release {
    pub tag: String,
    pub date: String,
    pub notes: String,
    /// The launcher's downloads are attached; until then it cannot be offered.
    #[serde(skip)]
    downloads: bool,
}

#[derive(Serialize)]
pub struct Versions {
    pub parts: Vec<Part>,
    /// By repository, newest first.
    pub releases: BTreeMap<&'static str, Vec<Release>>,
}

/// The parts in a tree of the repo. `read` gives a file's text, or nothing.
fn parts(files: &[&str], read: impl Fn(&str) -> String) -> Vec<Part> {
    let part = |id: String, title: String, source, file: &str, keys: &'static [&'static str], images: Vec<String>| {
        let version = parse_env(&read(file)).remove(keys[0]).unwrap_or_default();
        Part { id, title, source, version, file: file.into(), keys, images }
    };
    let mut found = Vec::new();
    let image = |flavor: &str, key: &str| parse_env(&read(&format!("flavors/{flavor}/versions.env"))).remove(key).filter(|i| !i.is_empty());
    let server = |flavor: &str| image(flavor, "SERVER_IMAGE").unwrap_or_default();
    // a flavor without LOGIN_IMAGE runs its login from its server image
    let login = |flavor: &str| image(flavor, "LOGIN_IMAGE").unwrap_or_else(|| server(flavor));
    for file in files {
        let Some(realm) = file.strip_prefix("realms/").and_then(|f| f.strip_suffix("/versions.env")) else { continue };
        let env = parse_env(&read(&format!("realms/{realm}/realm.env")));
        if env.get("ENABLED").is_some_and(|e| e == "0") {
            continue;
        }
        let name = env.get("REALM_NAME").cloned().unwrap_or_else(|| realm.into());
        let flavor = env.get("FLAVOR").map_or("forever", String::as_str);
        found.push(part(format!("world:{realm}"), name.clone(), CORE, file, &["WORLDSERVER_TAG", "WORLDSERVER_INIT_TAG"], vec![server(flavor)]));
        // the bot bridge has versions of its own (an upstream flavor's realm has none)
        found.push(part(format!("bridge:{realm}"), format!("{name} bot bridge"), BRIDGE, file, &["BOT_BRIDGE_TAG"], vec!["forever-bot-bridge".into()]));
    }
    for file in files {
        let Some(flavor) = file.strip_prefix("flavors/").and_then(|f| f.strip_suffix("/versions.env")) else { continue };
        // forever's login is ForeverBnetServer's, on its own versions; an upstream flavor's is built with its server
        let source = if flavor == "forever" { BNET } else { CORE };
        found.push(part(format!("login:{flavor}"), "Login server".into(), source, file, &["BNETSERVER_TAG"], vec![login(flavor)]));
    }
    found.push(part("web".into(), "Website".into(), LAUNCHER, "versions.env", &["WEB_TAG"], vec!["forever-web".into()]));
    found.push(part("launcher".into(), "Launcher for players".into(), LAUNCHER, "versions.env", &["LAUNCHER_TAG"], Vec::new()));
    // an empty version is a stub's: there is nothing to move yet
    found.retain(|p| !p.version.is_empty());
    found
}

/// The files under `paths` that origin/main of `repo` has, with their text.
async fn at_origin(repo: &Path, paths: &[&str], texts: &mut BTreeMap<String, String>) -> Result<()> {
    run::output("git", &["fetch", "--quiet", "origin", "main"], Some(repo)).await?;
    let args = [&["ls-tree", "-r", "--name-only", "origin/main", "--"][..], paths].concat();
    let all = run::output("git", &args, Some(repo)).await?;
    for file in all.lines().filter(|f| f.ends_with("versions.env") || f.ends_with("/realm.env")) {
        texts.insert(file.to_string(), run::output("git", &["show", &format!("origin/main:{file}")], Some(repo)).await?);
    }
    Ok(())
}

/// What origin/main pins, whatever the checkouts are at: that is what a pull request changes. The realms are the site
/// repo's (none when the site is not a git repository); this repo's realms/ is only an example.
async fn pinned(repo: &Path, site: Option<&Path>) -> Result<Vec<Part>> {
    let mut texts = BTreeMap::new();
    at_origin(repo, &["versions.env", "flavors"], &mut texts).await?;
    if let Some(site) = site {
        at_origin(site, &["realms"], &mut texts).await?;
    }
    let files: Vec<&str> = texts.keys().map(String::as_str).collect();
    Ok(parts(&files, |f| texts.get(f).cloned().unwrap_or_default()))
}

fn parse_releases(json: &str) -> Result<Vec<Release>> {
    #[derive(Deserialize)]
    struct Raw {
        tag_name: String,
        draft: bool,
        published_at: Option<String>,
        body: Option<String>,
        assets: Vec<serde_json::Value>,
    }
    let raw: Vec<Raw> = serde_json::from_str(json).map_err(|e| format!("GitHub's releases: {e}"))?;
    // ForeverCore also has upstream's releases, as forever-X.Y.Z: they have no images
    let ours = |r: &Raw| !r.draft && r.tag_name.strip_prefix('v').is_some_and(|v| v.starts_with(|c: char| c.is_ascii_digit()));
    let mut list: Vec<Release> = raw
        .into_iter()
        .filter(ours)
        .map(|r| Release { tag: r.tag_name, date: r.published_at.unwrap_or_default(), notes: plain(&r.body.unwrap_or_default()), downloads: !r.assets.is_empty() })
        .collect();
    list.sort_by(|a, b| b.date.cmp(&a.date));
    Ok(list)
}

/// release-please's notes without its links: "* **docker:** text ([#45](…)) ([9092bf8](…))" → "* docker: text (#45)".
fn plain(notes: &str) -> String {
    let mut lines = Vec::new();
    for line in notes.lines().filter(|l| !l.trim().is_empty() && !l.starts_with("## ")) {
        let mut out = String::new();
        let mut rest = line;
        while let Some((before, after)) = rest.split_once('[') {
            let link = after.split_once("](").and_then(|(text, tail)| tail.split_once(')').map(|(url, tail)| (text, url, tail)));
            let Some((text, url, tail)) = link else {
                out.push_str(before);
                out.push('[');
                rest = after;
                continue;
            };
            let commit = url.contains("/commit/").then(|| before.strip_suffix(" (").zip(tail.strip_prefix(')'))).flatten();
            match commit {
                Some((before, tail)) => {
                    out.push_str(before);
                    rest = tail;
                }
                None => {
                    out.push_str(before);
                    out.push_str(text);
                    rest = tail;
                }
            }
        }
        out.push_str(rest);
        lines.push(out.replace("**", "").trim_start_matches("### ").to_string());
    }
    lines.join("\n")
}

/// The GitHub owner of every source's releases. The server's releases moved here from blairham/ForeverCore (archived)
/// with 0.1.45, the first ForeverCoreProject/ForeverCore published.
const OWNER: &str = "ForeverCoreProject";

async fn releases(source: &str) -> Result<Vec<Release>> {
    let path = format!("repos/{OWNER}/{source}/releases?per_page=50");
    parse_releases(&run::output("gh", &["api", &path], None).await?)
}

pub async fn versions(repo: &Path) -> Result<Versions> {
    let site = editor::site_repo().ok();
    in_repos(repo, site.as_deref()).await
}

async fn in_repos(repo: &Path, site: Option<&Path>) -> Result<Versions> {
    let (parts, core, bnet, bridge, launcher) =
        tokio::join!(pinned(repo, site), releases(CORE), releases(BNET), releases(BRIDGE), releases(LAUNCHER));
    Ok(Versions { parts: parts?, releases: BTreeMap::from([(CORE, core?), (BNET, bnet?), (BRIDGE, bridge?), (LAUNCHER, launcher?)]) })
}

/// `text` with each key at `tag`. A key it does not have is an error: the file is not what this knows.
fn pin(text: &str, keys: &[&str], tag: &str) -> Result<String> {
    let mut text = text.to_string();
    for key in keys {
        let at = text.lines().position(|l| l.starts_with(&format!("{key}="))).ok_or_else(|| format!("There is no {key} to change."))?;
        let lines: Vec<String> = text.lines().enumerate().map(|(i, l)| if i == at { format!("{key}={tag}") } else { l.into() }).collect();
        text = lines.join("\n") + "\n";
    }
    Ok(text)
}

struct Move {
    part: Part,
    tag: String,
    back: bool,
}

/// The wishes (part → release) as changes, each checked against what there is.
fn moves(v: &Versions, wishes: &BTreeMap<String, String>) -> Result<Vec<Move>> {
    let mut moves = Vec::new();
    for (id, tag) in wishes {
        let part = v.parts.iter().find(|p| &p.id == id).ok_or_else(|| format!("origin/main has no {id}."))?;
        let list = &v.releases[part.source];
        let to = list.iter().position(|r| &r.tag == tag).ok_or_else(|| format!("{tag} is not a release of {}.", part.source))?;
        if part.id == "launcher" && !list[to].downloads {
            return Err(format!("Launcher {tag} has no downloads yet. Its release is still being built, or failed."));
        }
        if part.version != *tag {
            let back = list.iter().position(|r| r.tag == part.version).is_some_and(|from| to > from);
            moves.push(Move { part: part.clone(), tag: tag.clone(), back });
        }
    }
    if moves.is_empty() { Err("origin/main has these versions already.".into()) } else { Ok(moves) }
}

/// Whether the registry has the image: a release is published before its images are built.
async fn built(image: &str, tag: &str) -> Result<()> {
    let args = ["ecr", "describe-images", "--repository-name", image, "--image-ids", &format!("imageTag={tag}"), "--output", "text"];
    match run::output("aws", &args, None).await {
        Ok(_) => Ok(()),
        Err(e) if e.contains("ImageNotFoundException") => {
            Err(format!("The image {image}:{tag} is not in the registry. A build takes about 40 minutes after the release; if it is older, its build failed."))
        }
        Err(e) => Err(format!("The registry could not be asked whether {image}:{tag} is there, so nothing was changed.\n{e}")),
    }
}

fn describe(moves: &[&Move]) -> (String, String) {
    let mut by_tag = BTreeMap::<&str, Vec<&str>>::new();
    for m in moves {
        by_tag.entry(&m.tag).or_default().push(&m.part.title);
    }
    let title: Vec<String> = by_tag.iter().map(|(tag, names)| format!("{} {tag}", names.join(", "))).collect();
    let mut body = String::from("Made by Forever Control. The images are in the registry.\n\n| | From | To |\n|---|---|---|\n");
    for m in moves {
        body += &format!("| {} (`{}`) | {} | {}{} |\n", m.part.title, m.part.file, m.part.version, m.tag, if m.back { " (older)" } else { "" });
    }
    if moves.iter().any(|m| m.back && m.part.source == CORE) {
        body += "\nGoing back does not undo what the newer server changed in the databases.\n";
    }
    let site = moves.iter().any(|m| m.part.in_site());
    body += if site {
        "\nThe realm list is your site's, and this repo's gitops/ is written again from it. This deploys nothing. After \
         the merge: pull this repo where your site is, look at each realm's changes on Deploy, and apply them."
    } else {
        "\nThis deploys nothing. After the merge: update the checkout, look at each target's changes on Deploy, and apply them."
    };
    // the bot bridge is a sidecar in the world server's pod
    if moves.iter().any(|m| m.part.id.starts_with("world:") || m.part.id.starts_with("bridge:")) {
        body += " Applying a realm restarts its world server, which disconnects everyone on it.";
    }
    (format!("versions: {}", title.join("; ")), body)
}

/// Pins each move's file in the worktree `dir`.
fn pin_all(dir: &Path, moves: &[&Move]) -> Result<()> {
    for m in moves {
        let file = dir.join(&m.part.file);
        let text = std::fs::read_to_string(&file).map_err(|e| format!("{}: {e}", m.part.file))?;
        std::fs::write(&file, pin(&text, m.part.keys, &m.tag)?).map_err(|e| format!("{}: {e}", m.part.file))?;
    }
    Ok(())
}

/// Opens the pull requests that move the versions: one on the site repo for the realms', one here for the rest. Returns
/// their addresses, one a line.
pub async fn propose(repo: &Path, wishes: &BTreeMap<String, String>) -> Result<String> {
    let site = editor::site_repo().ok();
    propose_in(repo, site, wishes).await
}

async fn propose_in(repo: &Path, site: Option<PathBuf>, wishes: &BTreeMap<String, String>) -> Result<String> {
    let all = moves(&in_repos(repo, site.as_deref()).await?, wishes)?;
    let mut images: Vec<(&str, &str)> = all.iter().flat_map(|m| m.part.images.iter().map(|i| (i.as_str(), m.tag.as_str()))).collect();
    images.sort();
    images.dedup();
    for (image, tag) in images {
        built(image, tag).await?;
    }
    open(repo, site.as_deref(), &all).await
}

/// The pull requests themselves, the site's first.
async fn open(repo: &Path, site: Option<&Path>, all: &[Move]) -> Result<String> {
    let (realms, rest): (Vec<&Move>, Vec<&Move>) = all.iter().partition(|m| m.part.in_site());
    let time = std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH).unwrap().as_secs();
    let branch = format!("versions-{time}");
    let mut opened = Vec::new();
    if !realms.is_empty() {
        let site = site.ok_or("A realm's versions are in your site repo, and SITE_DIR is not one.")?;
        let (title, body) = describe(&realms);
        opened.push(editor::propose_site(site, &branch, &title, &body, async |dir: &Path, _: &Path| pin_all(dir, &realms)).await?);
    }
    if !rest.is_empty() {
        let (title, body) = describe(&rest);
        let made = editor::propose(repo, &branch, &title, &body, async |dir: &Path| pin_all(dir, &rest)).await;
        match made {
            Ok(url) => opened.push(url),
            Err(e) if !opened.is_empty() => return Err(format!("{e}\nThe realms' pull request is open: {}", opened[0])),
            Err(e) => return Err(e),
        }
    }
    Ok(opened.join("\n"))
}

#[cfg(test)]
mod tests {
    use super::*;

    fn files() -> BTreeMap<&'static str, &'static str> {
        BTreeMap::from([
            ("versions.env", "# WEB_TAG=no\nWEB_TAG=v1.1.0\n\nLAUNCHER_TAG=v1.1.0\nMYSQL_TAG=8.4\n"),
            ("flavors/forever/versions.env", "SERVER_IMAGE=server\nLOGIN_IMAGE=login\nBNETSERVER_TAG=v0.1.0\n"),
            ("flavors/stub/versions.env", "SERVER_IMAGE=other\nBNETSERVER_TAG=\n"),
            ("realms/live/pvp/versions.env", "WORLDSERVER_TAG=v0.2.0\nWORLDSERVER_INIT_TAG=v0.2.0\nBOT_BRIDGE_TAG=v1.0.0\n"),
            ("realms/live/pvp/realm.env", "REALM_NAME=Forever PvP\n"),
            ("realms/classic/versions.env", "WORLDSERVER_TAG=v0.1.0\n"),
            ("realms/classic/realm.env", "ENABLED=0\n"),
        ])
    }

    fn release(tag: &str, date: &str) -> Release {
        Release { tag: tag.into(), date: date.into(), notes: String::new(), downloads: tag != "v1.3.0" }
    }

    fn all() -> Versions {
        let files = files();
        let names: Vec<&str> = files.keys().copied().collect();
        Versions {
            parts: parts(&names, |f| files.get(f).unwrap_or(&"").to_string()),
            releases: BTreeMap::from([
                (CORE, vec![release("v0.3.0", "3"), release("v0.2.0", "2"), release("v0.1.0", "1")]),
                (BNET, vec![release("v0.1.1", "2"), release("v0.1.0", "1")]),
                (BRIDGE, vec![release("v1.1.0", "2"), release("v1.0.0", "1")]),
                (LAUNCHER, vec![release("v1.3.0", "3"), release("v1.2.0", "2"), release("v1.1.0", "1")]),
            ]),
        }
    }

    fn wish(id: &str, tag: &str) -> BTreeMap<String, String> {
        BTreeMap::from([(id.into(), tag.into())])
    }

    #[test]
    fn what_has_a_version() {
        let v = all();
        let ids: Vec<&str> = v.parts.iter().map(|p| p.id.as_str()).collect();
        assert_eq!(ids, ["world:live/pvp", "bridge:live/pvp", "login:forever", "web", "launcher"], "no stub");
        assert_eq!((v.parts[0].images.as_slice(), v.parts[0].keys), (&["server".to_string()][..], &["WORLDSERVER_TAG", "WORLDSERVER_INIT_TAG"][..]));
        assert_eq!((v.parts[1].source, v.parts[1].version.as_str(), v.parts[1].images.as_slice()), (BRIDGE, "v1.0.0", &["forever-bot-bridge".to_string()][..]));
        assert_eq!((v.parts[2].source, v.parts[2].version.as_str(), v.parts[2].images.as_slice()), (BNET, "v0.1.0", &["login".to_string()][..]));
        assert_eq!((v.parts[0].title.as_str(), v.parts[3].version.as_str()), ("Forever PvP", "v1.1.0"));
    }

    #[test]
    fn only_real_releases_of_known_parts() {
        let refused = |id: &str, tag: &str| moves(&all(), &wish(id, tag)).err().unwrap();
        assert!(refused("web", "v0.3.0").contains("not a release of ForeverLauncher"));
        assert!(refused("web", "v1.2.0\nX=1").contains("not a release"));
        assert!(refused("world:../x", "v0.3.0").contains("has no"));
        assert!(refused("web", "v1.1.0").contains("already"));
        // the login and the bot bridge take their own repositories' releases, not the world server's
        assert!(refused("login:forever", "v0.3.0").contains("not a release of ForeverBnetServer"));
        assert!(refused("bridge:live/pvp", "v0.3.0").contains("not a release of BotBridge"));
        assert!(moves(&all(), &wish("bridge:live/pvp", "v1.1.0")).is_ok());
        assert!(refused("launcher", "v1.3.0").contains("no downloads"));
        assert!(!moves(&all(), &wish("web", "v1.2.0")).unwrap()[0].back);
        assert!(moves(&all(), &wish("world:live/pvp", "v0.1.0")).unwrap()[0].back);
    }

    #[test]
    fn going_back_says_what_stays() {
        let back = describe(&refs(&moves(&all(), &wish("world:live/pvp", "v0.1.0")).unwrap()));
        assert_eq!(back.0, "versions: Forever PvP v0.1.0");
        assert!(back.1.contains("does not undo") && back.1.contains("restarts"));
        let web = describe(&refs(&moves(&all(), &wish("web", "v1.2.0")).unwrap()));
        assert!(!web.1.contains("does not undo") && !web.1.contains("restarts"));
    }

    #[test]
    fn pins_only_its_own_lines() {
        assert_eq!(pin(files()["versions.env"], &["WEB_TAG"], "v2").unwrap(), "# WEB_TAG=no\nWEB_TAG=v2\n\nLAUNCHER_TAG=v1.1.0\nMYSQL_TAG=8.4\n");
        assert!(pin("A=1\n", &["WEB_TAG"], "v2").is_err());
    }

    #[test]
    fn github_releases() {
        let json = r###"[
            {"tag_name":"forever-0.1.42","draft":false,"published_at":"2026-12-13","body":"","assets":[]},
            {"tag_name":"v0.1.0","draft":false,"published_at":"2026-12-14","body":null,"assets":[]},
            {"tag_name":"v0.3.0","draft":true,"published_at":null,"body":"","assets":[]},
            {"tag_name":"v0.2.0","draft":false,"published_at":"2026-12-15","assets":[{}],
             "body":"## [0.2.0](https://x/compare/a...b) (2026)\n\n\n### Added\n\n* **docker:** central login ([#45](https://x/issues/45)) ([9092bf8](https://x/commit/9092bf8))\n* a [b] c"}]"###;
        let list = parse_releases(json).unwrap();
        assert_eq!(list.iter().map(|r| r.tag.as_str()).collect::<Vec<_>>(), ["v0.2.0", "v0.1.0"]);
        assert_eq!(list[0].notes, "Added\n* docker: central login (#45)\n* a [b] c");
    }

    /// Reads this checkout's origin/main, GitHub and the registry; changes nothing. cargo test -- --ignored real_versions
    #[tokio::test]
    #[ignore]
    async fn real_versions() {
        let v = versions(Path::new("../..")).await.unwrap();
        for p in &v.parts {
            println!("{} {} {} {:?}", p.id, p.title, p.version, p.images);
            assert!(v.releases[p.source].iter().any(|r| r.tag == p.version), "{} runs a release", p.id);
            for image in &p.images {
                built(image, &p.version).await.unwrap();
            }
        }
        println!("{}", v.releases[CORE][0].notes);
        assert!(built("forever-web", "v999.0.0").await.unwrap_err().contains("not in the registry"));
        assert!(!built("no-such-repository", "v1").await.unwrap_err().contains("is not in the registry"));
    }

    fn refs(moves: &[Move]) -> Vec<&Move> {
        moves.iter().collect()
    }

    /// A realm's versions move on the site repo, with its gitops/ written again at the ForeverDeploy it vendors; the
    /// website's on this repo. gh cannot open a pull request on a bare repository, so the pushed branches are checked.
    #[tokio::test]
    async fn each_version_in_its_own_repo() {
        use editor::tests::{pushed, repo_with, site_with_standin};
        let dir = tempfile::tempdir().unwrap();
        let (site, vendored) = site_with_standin(dir.path()).await;
        let deploy = repo_with(dir.path(), "checkout", &[("versions.env", files()["versions.env"])]).await;
        let mut v = all();
        // the realm in the stand-in site
        v.parts[0].file = "realms/live/normal/versions.env".into();
        let realm = moves(&v, &wish("world:live/pvp", "v0.3.0")).unwrap();
        assert!(realm[0].part.in_site());
        let said = open(&deploy, Some(&site), &realm).await.unwrap_err();
        assert!(said.starts_with("gh pr failed") || said.starts_with("gh:"), "{said}");
        let site_git = dir.path().join("site.git");
        let branch = run::output("git", &["branch", "--list", "versions-*", "--format=%(refname:short)"], Some(&site_git)).await.unwrap();
        let branch = branch.trim();
        let text = run::output("git", &["show", &format!("{branch}:realms/live/normal/versions.env")], Some(&site_git)).await.unwrap();
        assert_eq!(text, "WORLDSERVER_TAG=v0.3.0\nWORLDSERVER_INIT_TAG=v0.3.0\nBOT_BRIDGE_TAG=v0.2.0\n", "the bot bridge stays");
        let written = run::output("git", &["show", &format!("{branch}:gitops/bases/written")], Some(&site_git)).await.unwrap();
        assert_eq!(written.trim(), vendored);
        assert!(pushed(dir.path(), "checkout", branch).await.is_empty(), "nothing on this repo for a realm");

        let web = moves(&v, &wish("web", "v1.2.0")).unwrap();
        let said = open(&deploy, None, &web).await.unwrap_err();
        assert!(said.starts_with("gh pr failed") || said.starts_with("gh:"), "{said}");
        let origin = dir.path().join("checkout.git");
        let branch = run::output("git", &["branch", "--list", "versions-*", "--format=%(refname:short)"], Some(&origin)).await.unwrap();
        let text = run::output("git", &["show", &format!("{}:versions.env", branch.trim())], Some(&origin)).await.unwrap();
        assert!(text.contains("\nWEB_TAG=v1.2.0\n"), "{text}");
        for repo in [&site, &deploy] {
            assert_eq!(run::output("git", &["worktree", "list"], Some(repo)).await.unwrap().lines().count(), 1);
        }
    }

    /// Without a site repo, a realm's versions are refused rather than changed here.
    #[tokio::test]
    async fn a_realm_needs_the_site() {
        let dir = tempfile::tempdir().unwrap();
        let moves = moves(&all(), &wish("world:live/pvp", "v0.3.0")).unwrap();
        let said = open(dir.path(), None, &moves).await.unwrap_err();
        assert!(said.contains("site repo"), "{said}");
        assert_eq!(refs(&moves).len(), 1);
    }
}
