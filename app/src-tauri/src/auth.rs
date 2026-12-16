//! The login: a Forever account that is a server administrator, checked by the server.
//!
//! The password goes to the bnetserver (as from the launcher), which answers with a token; the website says whether the
//! account behind that token is an administrator. Every command that reads or changes the server asks it again (lib.rs).

use crate::site::{config_dir, write_private, Result, Site};
use crate::website::Website;
use base64::Engine;
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use std::time::Duration;

/// The name in the bnetserver's certificate; its address is SITE_PUBLIC_ADDRESS.
const PORTAL: &str = "trinity.actual.battle.net";
const PORT: u16 = 8081;
pub const CA_FILE: &str = "forever_root_ca.crt";

#[derive(Clone, Serialize, Deserialize)]
pub struct Session {
    pub email: String,
    pub token: String,
}

fn session_file() -> std::path::PathBuf {
    config_dir().join("session.json")
}

impl Session {
    pub fn load() -> Option<Self> {
        serde_json::from_slice(&std::fs::read(session_file()).ok()?).ok()
    }

    pub fn save(&self) -> Result<()> {
        write_private(&session_file(), &serde_json::to_vec(self).unwrap())
    }

    pub fn clear() {
        let _ = std::fs::remove_file(session_file());
    }
}

struct Bnet {
    http: reqwest::Client,
}

impl Bnet {
    async fn new(site: &Site) -> Result<Self> {
        let file = site.dir.join(CA_FILE);
        let pem = std::fs::read(&file).map_err(|_| format!("No server certificate at {}. Run `make app-ca`.", file.display()))?;
        let ca = reqwest::Certificate::from_pem(&pem).map_err(|e| format!("{}: {e}", file.display()))?;
        let address = site.get("SITE_PUBLIC_ADDRESS")?;
        let ip = tokio::net::lookup_host((address, PORT)).await.ok().and_then(|mut a| a.find(|a| a.is_ipv4()));
        let http = reqwest::Client::builder()
            .use_rustls_tls()
            .tls_built_in_root_certs(false)
            .add_root_certificate(ca)
            .resolve(PORTAL, ip.ok_or("The server's address was not found.")?)
            .connect_timeout(Duration::from_secs(5))
            .timeout(Duration::from_secs(15))
            .build()
            .map_err(|e| e.to_string())?;
        Ok(Self { http })
    }

    async fn post(&self, path: &str, body: Option<Value>, ticket: Option<&str>) -> Result<Value> {
        let mut req = self.http.post(format!("https://{PORTAL}:{PORT}/bnetserver{path}"));
        if let Some(t) = ticket {
            let basic = base64::engine::general_purpose::STANDARD.encode(format!("{t}:"));
            req = req.header("Authorization", format!("Basic {basic}"));
        }
        req = match body {
            Some(b) => req.json(&b),
            None => req.header("Content-Length", "0"),
        };
        let res = req.send().await.map_err(|_| "The login server does not answer.")?;
        res.json().await.map_err(|_| "The login server gave an unexpected answer.".into())
    }
}

/// Logs in and checks that the account is an administrator; another account's token is given back at once.
pub async fn login(email: &str, password: &str, website_port: u16) -> Result<Session> {
    let site = Site::load()?;
    let bnet = Bnet::new(&site).await?;
    let inputs = json!({"version": "1.0", "inputs": [
        {"input_id": "account_name", "value": email}, {"input_id": "password", "value": password}]});
    let answer = bnet.post("/login/", Some(inputs), None).await?;
    let ticket = answer["login_ticket"].as_str().ok_or("Wrong e-mail address or password.")?;
    let answer = bnet.post("/launcher/remember/", None, Some(ticket)).await?;
    let token = answer["token"].as_str().ok_or("The login server gave an unexpected answer.")?.to_string();
    match Website::new(website_port, &token)?.require_admin().await {
        Ok(()) => Ok(Session { email: email.to_lowercase(), token }),
        Err(e) => {
            let _ = bnet.post("/launcher/forget/", None, Some(&token)).await;
            Err(e.to_string())
        }
    }
}

/// Makes the token worthless on the server too.
pub async fn forget(token: &str) {
    if let Ok(site) = Site::load() {
        if let Ok(bnet) = Bnet::new(&site).await {
            let _ = bnet.post("/launcher/forget/", None, Some(token)).await;
        }
    }
}
