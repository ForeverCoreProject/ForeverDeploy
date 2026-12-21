//! Forever Control: the realms, deploys and accounts of a Forever server, for its administrators.
//!
//! Every command except logging in starts with `admin`, which has the server confirm the login. What the pages hide or
//! disable is only for comfort: the rules are here, in the website and in the cluster's own credentials.

mod auth;
mod cluster;
mod deploy;
mod editor;
mod players;
mod run;
mod site;
mod tunnel;
mod versions;
mod website;

use auth::Session;
use cluster::Workload;
use serde::Serialize;
use serde_json::Value;
use site::{Result, Settings, Target, LIVE, LOCAL};
use std::collections::{BTreeMap, HashMap};
use std::path::PathBuf;
use std::sync::Mutex;
use std::time::{Duration, Instant};
use tauri::{AppHandle, Emitter, Manager, State};
use website::{Failure, Website};

/// A diff someone has been shown: what an apply of that target may do.
struct Review {
    commit: String,
    fingerprint: String,
}

struct App {
    settings: Mutex<Settings>,
    session: Mutex<Option<Session>>,
    /// When the server last confirmed the login.
    confirmed: Mutex<Option<Instant>>,
    tunnel: tokio::sync::Mutex<tunnel::Tunnel>,
    /// By (repo, context, target).
    reviews: Mutex<HashMap<(String, String, String), Review>>,
    /// One diff or apply at a time.
    deploying: tokio::sync::Mutex<()>,
}

/// Looking may rely on a confirmation this old; changing something never does.
const CONFIRMED_FOR: Duration = Duration::from_secs(60);

#[derive(PartialEq)]
enum To {
    Look,
    Change,
}

impl App {
    fn repo(&self) -> PathBuf {
        PathBuf::from(&self.settings.lock().unwrap().repo)
    }

    fn context(&self) -> String {
        self.settings.lock().unwrap().context.clone()
    }

    fn log_out(&self) {
        Session::clear();
        *self.session.lock().unwrap() = None;
        *self.confirmed.lock().unwrap() = None;
        self.reviews.lock().unwrap().clear();
    }
}

/// The website with the login's token, once the server has confirmed that it is an administrator's. Without an answer
/// from the server nobody is let through.
async fn admin(app: &AppHandle, to: To) -> Result<Website> {
    let state = app.state::<App>();
    let token = state.session.lock().unwrap().as_ref().map(|s| s.token.clone());
    let Some(token) = token else {
        let _ = app.emit("logged-out", ());
        return Err("Log in first.".into());
    };
    let mut site = Website::new(state.tunnel.lock().await.port().await?, &token)?;
    let fresh = state.confirmed.lock().unwrap().is_some_and(|t| t.elapsed() < CONFIRMED_FOR);
    if to == To::Look && fresh {
        return Ok(site);
    }
    let mut answer = site.require_admin().await;
    if answer == Err(Failure::Unreachable) {
        // the website's pod was replaced (a deploy does that): the tunnel led to the old one
        let port = {
            let mut tunnel = state.tunnel.lock().await;
            tunnel.close();
            tunnel.port().await?
        };
        site = Website::new(port, &token)?;
        answer = site.require_admin().await;
    }
    answer.map_err(|f| failed(app, f))?;
    *state.confirmed.lock().unwrap() = Some(Instant::now());
    Ok(site)
}

/// The message for a failure; a login that no longer counts ends here.
fn failed(app: &AppHandle, failure: Failure) -> String {
    if let Failure::LoggedOut(_) = failure {
        app.state::<App>().log_out();
        let _ = app.emit("logged-out", ());
    }
    failure.to_string()
}

// ---------------------------------------------------------------------------------------------------- login, settings

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct Start {
    email: Option<String>,
    last_email: String,
    repo: String,
    context: String,
}

#[tauri::command]
fn start(state: State<'_, App>) -> Start {
    let s = state.settings.lock().unwrap().clone();
    Start { email: state.session.lock().unwrap().as_ref().map(|s| s.email.clone()), last_email: s.last_email, repo: s.repo, context: s.context }
}

#[tauri::command]
async fn login(app: AppHandle, state: State<'_, App>, email: String, password: String, keep: bool) -> Result<()> {
    let port = state.tunnel.lock().await.port().await?;
    let session = auth::login(email.trim(), &password, port).await?;
    if keep {
        session.save()?;
    } else {
        Session::clear();
    }
    {
        let mut settings = state.settings.lock().unwrap();
        settings.last_email = session.email.clone();
        let _ = settings.save();
    }
    *state.session.lock().unwrap() = Some(session);
    *state.confirmed.lock().unwrap() = Some(Instant::now());
    if let Some(main) = app.get_webview_window("main") {
        let _ = main.show();
        let _ = main.set_focus();
        let _ = main.emit("logged-in", ());
    }
    if let Some(window) = app.get_webview_window("login") {
        let _ = window.close();
    }
    Ok(())
}

#[tauri::command]
async fn logout(app: AppHandle, state: State<'_, App>) -> Result<()> {
    let token = state.session.lock().unwrap().as_ref().map(|s| s.token.clone());
    state.log_out();
    let _ = app.emit("logged-out", ());
    if let Some(token) = token {
        auth::forget(&token).await;
    }
    Ok(())
}

/// The login window in place of the app's.
#[tauri::command]
async fn show_login(app: AppHandle) -> Result<()> {
    if let Some(window) = app.get_webview_window("login") {
        let _ = window.set_focus();
        return Ok(());
    }
    let window = tauri::WebviewWindowBuilder::new(&app, "login", tauri::WebviewUrl::App("login.html".into()))
        .title("Forever Control")
        .inner_size(412.0, 685.0)
        .resizable(false)
        .maximizable(false)
        .theme(Some(tauri::Theme::Dark))
        .title_bar_style(tauri::TitleBarStyle::Overlay)
        .hidden_title(true)
        .center();
    let window = match window.build() {
        Ok(w) => w,
        Err(_) if app.get_webview_window("login").is_some() => return Ok(()),
        Err(e) => return Err(e.to_string()),
    };
    if let Some(main) = app.get_webview_window("main") {
        let _ = main.hide();
    }
    let handle = app.clone();
    window.on_window_event(move |event| {
        if let tauri::WindowEvent::Destroyed = event {
            if handle.state::<App>().session.lock().unwrap().is_none() {
                handle.exit(0);
            }
        }
    });
    Ok(())
}

#[tauri::command]
async fn set_context(app: AppHandle, state: State<'_, App>, context: String) -> Result<()> {
    admin(&app, To::Look).await?;
    if context != LIVE && context != LOCAL {
        return Err("Unknown cluster.".into());
    }
    let mut settings = state.settings.lock().unwrap();
    settings.context = context;
    settings.save()
}

#[tauri::command]
async fn set_repo(app: AppHandle, state: State<'_, App>, repo: String) -> Result<()> {
    // its Makefile is run from now on: a change, not a look
    admin(&app, To::Change).await?;
    if site::targets(&PathBuf::from(&repo)).is_empty() {
        return Err("That folder is not a ForeverDeploy checkout.".into());
    }
    let mut settings = state.settings.lock().unwrap();
    settings.repo = repo;
    settings.save()
}

// ---------------------------------------------------------------------------------------------------- realms

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct Realms {
    workloads: Vec<Workload>,
    /// Real players on the realm the website manages; null when nothing can say.
    players: Option<Vec<String>>,
    bots_online: u32,
    /// Rulesets the checkout describes that this cluster does not have yet.
    missing: Vec<site::Realm>,
    /// REALMs of rulesets that run here and are no longer in the checkout, though their group is.
    gone: Vec<String>,
    /// The realm groups of the checkout, with their rulesets.
    groups: BTreeMap<String, Vec<String>>,
}

/// The checkout's realm groups; realms of the older layout have none.
fn groups(known: &[site::Realm]) -> BTreeMap<String, Vec<String>> {
    let mut groups = BTreeMap::<String, Vec<String>>::new();
    for (group, ruleset) in known.iter().filter(|r| r.enabled).filter_map(|r| r.id.split_once('/')) {
        groups.entry(group.into()).or_default().push(ruleset.into());
    }
    groups
}

/// The REALM of a world server whose group the checkout has, but not the ruleset.
fn gone(w: &Workload, known: &[site::Realm]) -> Option<String> {
    let ruleset = w.name.strip_prefix("world-").filter(|_| w.role == "world")?;
    let id = format!("{}/{ruleset}", w.namespace);
    (groups(known).contains_key(&w.namespace) && !known.iter().any(|r| r.id == id)).then_some(id)
}

#[tauri::command]
async fn realms(app: AppHandle, state: State<'_, App>) -> Result<Realms> {
    let website = admin(&app, To::Look).await?;
    let context = state.context();
    let repo = state.repo();
    let known = site::realms(&repo);
    let mut workloads = cluster::workloads(&context, &known).await?;
    cluster::pin(&mut workloads, &known, &repo);
    let here = |r: &&site::Realm| r.enabled && r.id.contains('/') && !workloads.iter().any(|w| w.namespace == r.namespace && w.name == r.workload);
    let missing = known.iter().filter(here).cloned().collect();
    let gone = workloads.iter().filter_map(|w| gone(w, &known)).collect();
    let groups = groups(&known);
    let status = if context == LIVE { website.status().await.ok() } else { None };
    Ok(Realms { workloads, missing, gone, groups, bots_online: status.as_ref().map_or(0, |s| s.bots_online), players: status.map(|s| s.players) })
}

/// Done, or what to confirm first: send it again with `force`.
#[derive(Debug, PartialEq, Serialize)]
#[serde(rename_all = "camelCase")]
struct Outcome {
    done: bool,
    confirm: Option<String>,
}

const DONE: Outcome = Outcome { done: true, confirm: None };

/// What to confirm before these world servers of the live cluster go down; None when nobody is on them.
/// `players`: those on the realm the website manages, None when it could not say.
fn warning(context: &str, worlds: &[&Workload], players: Option<&[String]>) -> Option<String> {
    let running: Vec<_> = worlds.iter().filter(|w| w.state != "stopped").collect();
    if context != LIVE || running.is_empty() {
        return None;
    }
    let mut says = Vec::new();
    for w in running {
        match players.filter(|_| w.managed) {
            Some([]) => {}
            Some(p) => says.push(format!("{} online on {} and will be disconnected: {}.", if p.len() == 1 { "1 player is".into() } else { format!("{} players are", p.len()) }, w.title, p.join(", "))),
            None => says.push(format!("Nobody can say who is online on {}. Anyone who is will be disconnected.", w.title)),
        }
    }
    (!says.is_empty()).then(|| says.join("\n"))
}

#[tauri::command]
async fn act(app: AppHandle, state: State<'_, App>, action: String, namespace: String, name: String, force: bool) -> Result<Outcome> {
    let website = admin(&app, To::Change).await?;
    let context = state.context();
    // only what `workloads` recognizes as the server's, never a name as the page sent it
    let workloads = cluster::workloads(&context, &site::realms(&state.repo())).await?;
    let w = workloads.iter().find(|w| w.namespace == namespace && w.name == name).ok_or("That is not running any more.")?;
    let args = cluster::action_args(&context, &action, w).ok_or("Unknown action.")?;
    if context == LIVE && w.managed {
        // the website does it: it checks for players itself and logs who asked
        return match website.server(&action, "worldserver", force || action == "start").await {
            Ok(()) => Ok(DONE),
            Err(Failure::PlayersOnline(p)) => Ok(Outcome { done: false, confirm: warning(&context, &[w], Some(&p)) }),
            Err(f) => Err(failed(&app, f)),
        };
    }
    if w.role == "world" && action != "start" && !force {
        if let Some(confirm) = warning(&context, &[w], None) {
            return Ok(Outcome { done: false, confirm: Some(confirm) });
        }
    }
    let args: Vec<&str> = args.iter().map(String::as_str).collect();
    run::output("kubectl", &args, None).await?;
    Ok(DONE)
}

// ---------------------------------------------------------------------------------------------------- rulesets

#[tauri::command]
async fn ruleset_plan(app: AppHandle, state: State<'_, App>, wish: editor::Wish) -> Result<Value> {
    admin(&app, To::Look).await?;
    let _one = state.deploying.lock().await;
    editor::plan(&state.repo(), &state.context(), &wish).await
}

/// Opens the pull requests (one address a line) in the browser too.
async fn proposed(urls: Result<String>) -> Result<String> {
    let urls = urls?;
    for url in urls.lines() {
        let _ = run::output("open", &[url], None).await;
    }
    Ok(urls)
}

#[tauri::command]
async fn ruleset_add(app: AppHandle, state: State<'_, App>, wish: editor::Wish) -> Result<String> {
    admin(&app, To::Change).await?;
    let _one = state.deploying.lock().await;
    proposed(editor::add(&wish).await).await
}

#[tauri::command]
async fn ruleset_remove(app: AppHandle, state: State<'_, App>, realm: String, typed: String) -> Result<String> {
    admin(&app, To::Change).await?;
    if typed.trim() != realm {
        return Err(format!("Type {realm} to remove it."));
    }
    let _one = state.deploying.lock().await;
    proposed(editor::remove(&realm).await).await
}

/// The checkout, with what keeps it from changing this cluster.
async fn checkout(repo: &std::path::Path, context: &str) -> Result<deploy::Checkout> {
    let mut checkout = deploy::checkout(repo).await?;
    if context != LIVE {
        checkout.blockers.clear();
        return Ok(checkout);
    }
    let known = site::realms(repo);
    checkout.blockers.extend(second_server(&known, &cluster::workloads(context, &known).await?));
    Ok(checkout)
}

/// Realm groups have namespaces of their own: next to the server from before them, an apply would start a second one on
/// the same databases. The move between them is made by hand, once.
fn second_server(known: &[site::Realm], workloads: &[Workload]) -> Option<String> {
    let old = workloads.iter().any(|w| w.namespace == "forever" && w.name == "worldserver");
    (!groups(known).is_empty() && old).then(|| {
        "The live server still runs in its old place (worldserver in the namespace forever), and this checkout has the new realm groups. \
         Applying it would start a second server on the same databases. Move the live server first."
            .into()
    })
}

/// The checkout, when a change to this cluster may come from it.
async fn source(state: &App, context: &str) -> Result<PathBuf> {
    let repo = state.repo();
    let blockers = checkout(&repo, context).await?.blockers;
    if blockers.is_empty() { Ok(repo) } else { Err(blockers.join("\n")) }
}

#[tauri::command]
async fn ruleset_databases(app: AppHandle, state: State<'_, App>, realm: String) -> Result<String> {
    admin(&app, To::Change).await?;
    let context = state.context();
    let _one = state.deploying.lock().await;
    editor::in_cluster(&source(&state, &context).await?, &context, "databases", &realm).await
}

/// Deletes from the cluster what a ruleset that is out of the repo left there; its databases stay.
#[tauri::command]
async fn ruleset_retire(app: AppHandle, state: State<'_, App>, realm: String, typed: String, force: bool) -> Result<Outcome> {
    admin(&app, To::Change).await?;
    if typed.trim() != realm {
        return Err(format!("Type {realm} to delete it."));
    }
    let context = state.context();
    let _one = state.deploying.lock().await;
    let repo = source(&state, &context).await?;
    let known = site::realms(&repo);
    let workloads = cluster::workloads(&context, &known).await?;
    let w = workloads.iter().find(|w| gone(w, &known).as_deref() == Some(realm.as_str())).ok_or("That realm is not one left over from a removal.")?;
    if !force {
        if let Some(confirm) = warning(&context, &[w], None) {
            return Ok(Outcome { done: false, confirm: Some(confirm) });
        }
    }
    editor::in_cluster(&repo, &context, "retire", &realm).await?;
    Ok(DONE)
}

#[tauri::command]
async fn update_checkout(app: AppHandle, state: State<'_, App>) -> Result<()> {
    admin(&app, To::Change).await?;
    let _one = state.deploying.lock().await;
    editor::update(&state.repo()).await
}

// ---------------------------------------------------------------------------------------------------- versions

#[tauri::command]
async fn versions(app: AppHandle, state: State<'_, App>) -> Result<versions::Versions> {
    admin(&app, To::Look).await?;
    versions::versions(&state.repo()).await
}

#[tauri::command]
async fn propose_versions(app: AppHandle, state: State<'_, App>, wishes: BTreeMap<String, String>) -> Result<String> {
    admin(&app, To::Change).await?;
    let _one = state.deploying.lock().await;
    proposed(versions::propose(&state.repo(), &wishes).await).await
}

// ---------------------------------------------------------------------------------------------------- deploys

#[derive(Serialize)]
struct Deploys {
    repo: String,
    checkout: deploy::Checkout,
    targets: Vec<Target>,
}

#[tauri::command]
async fn deploys(app: AppHandle, state: State<'_, App>) -> Result<Deploys> {
    admin(&app, To::Look).await?;
    let repo = state.repo();
    let targets = site::targets(&repo);
    if targets.is_empty() {
        return Err("Choose your ForeverDeploy checkout first.".into());
    }
    let checkout = checkout(&repo, &state.context()).await?;
    Ok(Deploys { repo: repo.display().to_string(), checkout, targets })
}

#[derive(Serialize)]
struct Diff {
    text: String,
    empty: bool,
    objects: Vec<deploy::Object>,
    /// Applying it restarts a world server.
    restarts: bool,
    /// What applying it would replace that is not what the checkout pins.
    replaces: Vec<String>,
}

/// The workloads a diff changes that run something other than what the checkout pins.
async fn replaced(repo: &std::path::Path, context: &str, objects: &[deploy::Object]) -> Result<Vec<Workload>> {
    let known = site::realms(repo);
    let mut workloads = cluster::workloads(context, &known).await?;
    cluster::pin(&mut workloads, &known, repo);
    let changed = |w: &Workload| objects.iter().any(|o| o.namespace == w.namespace && o.name == w.name && o.kind == w.kind);
    Ok(workloads.into_iter().filter(|w| changed(w) && w.drifted()).collect())
}

fn target(repo: &std::path::Path, id: &str) -> Result<Target> {
    site::targets(repo).into_iter().find(|t| t.id == id).ok_or_else(|| "The checkout no longer has that.".into())
}

#[tauri::command]
async fn diff(app: AppHandle, state: State<'_, App>, id: String) -> Result<Diff> {
    admin(&app, To::Look).await?;
    let (repo, context) = (state.repo(), state.context());
    let target = target(&repo, &id)?;
    let _one = state.deploying.lock().await;
    let key = (repo.display().to_string(), context.clone(), id);
    state.reviews.lock().unwrap().remove(&key);
    let commit = deploy::checkout(&repo).await?.commit;
    let text = deploy::diff(&repo, &context, &target).await?;
    state.reviews.lock().unwrap().insert(key, Review { commit, fingerprint: deploy::fingerprint(&text) });
    let objects = deploy::objects(&text);
    let replaces = replaced(&repo, &context, &objects).await?.iter().map(Workload::replaced).collect();
    Ok(Diff { empty: deploy::is_empty(&text), restarts: objects.iter().any(deploy::Object::is_world), replaces, objects, text })
}

#[tauri::command]
async fn apply(app: AppHandle, state: State<'_, App>, id: String, force: bool) -> Result<Outcome> {
    let website = admin(&app, To::Change).await?;
    let (repo, context) = (state.repo(), state.context());
    let target = target(&repo, &id)?;
    let _one = state.deploying.lock().await;
    let key = (repo.display().to_string(), context.clone(), id);
    let reviewed = state.reviews.lock().unwrap().get(&key).map(|r| (r.commit.clone(), r.fingerprint.clone()));
    let (commit, fingerprint) = reviewed.ok_or("Look at the diff first.")?;
    let checkout = checkout(&repo, &context).await?;
    if !checkout.blockers.is_empty() {
        return Err(checkout.blockers.join("\n"));
    }
    let _ = app.emit("deploy-line", "Checking that the diff is still the one you read…");
    let now = deploy::diff(&repo, &context, &target).await?;
    if checkout.commit != commit || deploy::fingerprint(&now) != fingerprint {
        state.reviews.lock().unwrap().remove(&key);
        return Err("The changes are no longer the ones you read. Look at the diff again.".into());
    }
    let changed = deploy::objects(&now);
    if !force {
        // everything to confirm, in one question
        let mut says: Vec<String> = replaced(&repo, &context, &changed).await?.iter().map(Workload::replaced).collect();
        if changed.iter().any(deploy::Object::is_world) {
            let workloads = cluster::workloads(&context, &site::realms(&repo)).await?;
            let worlds: Vec<&Workload> = workloads.iter().filter(|w| changed.iter().any(|o| o.is_world() && o.namespace == w.namespace && o.name == w.name)).collect();
            let players = website.status().await.ok().map(|s| s.players);
            says.extend(warning(&context, &worlds, players.as_deref()));
        }
        if !says.is_empty() {
            return Ok(Outcome { done: false, confirm: Some(says.join("\n")) });
        }
    }
    state.reviews.lock().unwrap().remove(&key);
    deploy::apply(&repo, &context, &target, |l| {
        let _ = app.emit("deploy-line", l);
    })
    .await?;
    Ok(DONE)
}

// ---------------------------------------------------------------------------------------------------- players

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct Players {
    realm: website::RealmStatus,
    players: Vec<String>,
    bots_online: u32,
    /// `server info`: uptime, and the time left when a restart is counting down. None when the server does not answer.
    info: Option<String>,
}

/// The live realm the website manages, whichever cluster is chosen: the only one it can send commands to.
#[tauri::command]
async fn players(app: AppHandle) -> Result<Players> {
    let website = admin(&app, To::Look).await?;
    let status = website.status().await.map_err(|f| failed(&app, f))?;
    let info = if status.realm.online { website.console("server info").await.ok() } else { None };
    Ok(Players { realm: status.realm, players: status.players, bots_online: status.bots_online, info })
}

#[tauri::command]
async fn order(app: AppHandle, order: players::Order) -> Result<String> {
    let website = admin(&app, To::Change).await?;
    website.console(&order.command()?).await.map_err(|f| failed(&app, f))
}

// ---------------------------------------------------------------------------------------------------- accounts

#[tauri::command]
async fn accounts(app: AppHandle, query: String) -> Result<Value> {
    admin(&app, To::Look).await?.accounts(&query).await.map_err(|f| failed(&app, f))
}

#[tauri::command]
async fn set_level(app: AppHandle, account: u32, security: u8, realm: i64) -> Result<()> {
    admin(&app, To::Change).await?.set_level(account, security, realm).await.map_err(|f| failed(&app, f))
}

pub fn run() {
    tauri::Builder::default()
        .plugin(tauri_plugin_dialog::init())
        .manage(App {
            settings: Mutex::new(Settings::load()),
            session: Mutex::new(Session::load()),
            confirmed: Mutex::new(None),
            tunnel: Default::default(),
            reviews: Default::default(),
            deploying: Default::default(),
        })
        .invoke_handler(tauri::generate_handler![
            start, login, logout, show_login, set_context, set_repo, realms, act, deploys, diff, apply, accounts, set_level,
            ruleset_plan, ruleset_add, ruleset_remove, ruleset_databases, ruleset_retire, update_checkout,
            versions, propose_versions, players, order
        ])
        .setup(|app| {
            // the app's window is made hidden (tauri.conf.json); without a login its page asks for the login window
            if app.state::<App>().session.lock().unwrap().is_some() {
                if let Some(main) = app.get_webview_window("main") {
                    let _ = main.show();
                }
            }
            Ok(())
        })
        .build(tauri::generate_context!())
        .expect("error while building Forever Control")
        .run(|app, event| {
            if let tauri::RunEvent::Exit = event {
                if let Ok(mut tunnel) = app.state::<App>().tunnel.try_lock() {
                    tunnel.close();
                }
            }
        });
}

#[cfg(test)]
mod tests {
    use super::*;

    fn world(title: &str, state: &'static str, managed: bool) -> Workload {
        Workload {
            role: "world", title: title.into(), realm: String::new(), namespace: "n".into(), name: "world-x".into(), kind: "Deployment".into(),
            state, version: String::new(), restarts: 0, since: None, managed, pinned: String::new(),
        }
    }

    #[test]
    fn who_is_disconnected() {
        let (main, pvp) = (world("Forever", "running", true), world("PvP", "running", false));
        let nobody: &[String] = &[];
        let two = ["Arthas".to_string(), "Jaina".to_string()];
        assert_eq!(warning(LIVE, &[&main], Some(nobody)), None);
        assert!(warning(LIVE, &[&main], Some(&two)).unwrap().contains("2 players are online on Forever and will be disconnected: Arthas, Jaina."));
        assert!(warning(LIVE, &[&main], None).unwrap().contains("Nobody can say"));
        assert!(warning(LIVE, &[&main, &pvp], Some(nobody)).unwrap().contains("PvP"), "the website knows only its own realm");
        assert_eq!(warning(LIVE, &[&world("Forever", "stopped", true)], None), None);
        assert_eq!(warning(LOCAL, &[&pvp], None), None);
    }

    #[test]
    fn a_test_build_is_not_what_is_pinned() {
        let mut w = world("PTR", "running", false);
        assert!(!w.drifted(), "nothing pinned, nothing to say");
        w.pinned = "v1".into();
        w.version = "v1".into();
        assert!(!w.drifted());
        w.version = "local-landing1".into();
        assert!(w.drifted() && w.replaced().contains("runs local-landing1, not v1"));
    }

    #[test]
    fn leftovers() {
        let realm = |id: &str| site::Realm {
            id: id.into(), name: String::new(), kind: String::new(), enabled: true, version: String::new(), namespace: String::new(), workload: String::new(),
        };
        let at = |ns: &str, name: &str| Workload { namespace: ns.into(), name: name.into(), ..world("x", "running", false) };
        let known = [realm("live/normal"), realm("classic")];
        assert_eq!(gone(&at("live", "world-pvp"), &known).as_deref(), Some("live/pvp"));
        assert_eq!(gone(&at("live", "world-normal"), &known), None);
        assert_eq!(gone(&at("ptr", "world-normal"), &known), None, "a checkout without that group knows nothing about it");
        assert_eq!(gone(&at("forever", "worldserver"), &known), None);
        assert_eq!(groups(&known).len(), 1);
    }

    #[test]
    fn no_second_server_next_to_the_old_one() {
        let realm = |id: &str| site::Realm {
            id: id.into(), name: String::new(), kind: String::new(), enabled: true, version: String::new(), namespace: String::new(), workload: String::new(),
        };
        let at = |ns: &str, name: &str, state| Workload { namespace: ns.into(), name: name.into(), ..world("x", state, false) };
        let old = [at("forever", "worldserver", "stopped")];
        assert!(second_server(&[realm("live/normal")], &old).is_some(), "stopped too: it can start again");
        assert_eq!(second_server(&[realm("forever")], &old), None, "the old layout is what runs");
        assert_eq!(second_server(&[realm("live/normal")], &[at("live", "world-normal", "running")]), None);
    }

    /// Against the real clusters, reading only: `cargo test -- --ignored --nocapture`, from a checkout with a site.env.
    #[tokio::test]
    #[ignore]
    async fn real_clusters() {
        let repo = PathBuf::from(env!("CARGO_MANIFEST_DIR")).join("../..");
        for context in [LIVE, LOCAL] {
            for w in cluster::workloads(context, &site::realms(&repo)).await.unwrap() {
                println!("{context}: {} {} {} {}/{} managed={}", w.role, w.title, w.state, w.namespace, w.name, w.managed);
            }
        }
        let mut tunnel = tunnel::Tunnel::default();
        let port = tunnel.port().await.unwrap();
        let nobody = Website::new(port, &"0".repeat(64)).unwrap();
        assert!(matches!(nobody.require_admin().await, Err(Failure::LoggedOut(_))), "a made-up token is refused");
        assert!(nobody.accounts("").await.is_err());
        let refused = auth::login("nobody@example.invalid", "not-a-password", port).await.err().unwrap();
        assert_eq!(refused, "Wrong e-mail address or password.");
        let target = site::targets(&repo).into_iter().find(|t| t.id == "web").unwrap();
        let first = deploy::diff(&repo, LIVE, &target).await.unwrap();
        let second = deploy::diff(&repo, LIVE, &target).await.unwrap();
        assert_eq!(deploy::fingerprint(&first), deploy::fingerprint(&second));
        println!("web-diff: empty={} objects={:?}", deploy::is_empty(&first), deploy::objects(&first));
        println!("checkout: {:?}", deploy::checkout(&repo).await.unwrap());
        // a diff that does show something: one changed line of news, put back afterwards
        let news = repo.join("website/breaking-news.txt");
        let was = std::fs::read(&news).unwrap();
        std::fs::write(&news, [was.as_slice(), b"changed"].concat()).unwrap();
        let changed = deploy::diff(&repo, LIVE, &target).await;
        let blocked = deploy::checkout(&repo).await;
        std::fs::write(&news, &was).unwrap();
        let changed = changed.unwrap();
        assert!(deploy::objects(&changed).iter().any(|o| o.name == "forever-breaking-news"));
        assert_ne!(deploy::fingerprint(&changed), deploy::fingerprint(&first));
        assert!(blocked.unwrap().blockers.iter().any(|b| b.contains("uncommitted")));
        tunnel.close();
    }
}
