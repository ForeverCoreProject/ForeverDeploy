//! The way to the live website: a kubectl port-forward. The website's public address may be plain HTTP, which an
//! administrator's token must never cross; this goes through the cluster's API server over TLS instead, and only for
//! someone with credentials for the cluster.

use crate::run;
use crate::site::{Result, LIVE};
use std::time::Duration;
use tokio::io::{AsyncBufReadExt, BufReader};
use tokio::process::Child;

#[derive(Default)]
pub struct Tunnel {
    open: Option<(Child, u16)>,
}

impl Tunnel {
    /// The local port of the website, opening the tunnel when there is none.
    pub async fn port(&mut self) -> Result<u16> {
        if let Some((child, port)) = &mut self.open {
            if matches!(child.try_wait(), Ok(None)) {
                return Ok(*port);
            }
        }
        self.close();
        let workloads = crate::cluster::workloads(LIVE, &[]).await?;
        let web = workloads.iter().find(|w| w.role == "website" && w.state == "running").ok_or("The website is not running in the cluster.")?;
        let what = format!("deployment/{}", web.name);
        // the container port as the Deployment names it; kubectl picks a free port on this machine
        let query = "jsonpath={.spec.template.spec.containers[0].ports[0].containerPort}";
        let port = run::output("kubectl", &["--context", LIVE, "-n", &web.namespace, "get", &what, "-o", query], None).await?;
        let forward = format!(":{}", port.trim());
        let args = ["--context", LIVE, "-n", &web.namespace, "port-forward", "--address", "127.0.0.1", &what, &forward];
        let mut child = run::command("kubectl", &args, None).stderr(std::process::Stdio::null()).spawn().map_err(|e| format!("kubectl: {e}"))?;
        let mut lines = BufReader::new(child.stdout.take().unwrap()).lines();
        let first = tokio::time::timeout(Duration::from_secs(20), lines.next_line()).await;
        let local = first.ok().and_then(|l| l.ok()).flatten().and_then(|l| local_port(&l)).ok_or("The tunnel to the website did not open.")?;
        // kubectl writes a line per connection: keep reading, or it would stop on a full or closed pipe
        tokio::spawn(async move { while let Ok(Some(_)) = lines.next_line().await {} });
        self.open = Some((child, local));
        Ok(local)
    }

    pub fn close(&mut self) {
        if let Some((mut child, _)) = self.open.take() {
            let _ = child.start_kill();
        }
    }
}

/// "Forwarding from 127.0.0.1:54321 -> 8000"
fn local_port(line: &str) -> Option<u16> {
    line.strip_prefix("Forwarding from 127.0.0.1:")?.split_whitespace().next()?.parse().ok()
}

#[cfg(test)]
mod tests {
    #[test]
    fn the_port_kubectl_chose() {
        assert_eq!(super::local_port("Forwarding from 127.0.0.1:54321 -> 8000"), Some(54321));
        assert_eq!(super::local_port("error: unable to forward port"), None);
    }
}
