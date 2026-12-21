# AWS EKS for the ForeverCore server and website

Terraform for a small EKS cluster in your own AWS account that runs the server (`../k8s/overlays/eks`) and the
sign-up website (ForeverLauncher `k8s/`). Minimal on purpose: one cluster, two nodes, no service mesh,
no ExternalDNS. MySQL runs in the cluster on EBS by default, or on RDS with `enable_rds` (`rds.tf`), which keeps the
accounts and characters outside the cluster with point-in-time restore.

| File | What it creates |
|---|---|
| `main.tf` | VPC (2 AZs, public + private subnets, one NAT gateway); EKS (managed node group, AL2023 arm64); add-ons VPC CNI, kube-proxy, CoreDNS, EKS Pod Identity agent, EBS CSI driver (Pod Identity role); the AWS Load Balancer Controller (Helm, Pod Identity role); StorageClasses `gp3` (default) and `gp3-mysql` (Retain, backup tag) |
| `ecr.tf` | ECR repositories `forever-trinitycore`, `forever-bot-bridge`, `forever-web`: scan on push, keep the last 15 tagged images, untagged ones 7 days |
| `data.tf` | Private S3 bucket for the game data (public access blocked, SSE-S3, TLS only) and the read-only role that only the `forever/game-data-sync` service account gets (Pod Identity) |
| `dns.tf` | Two Elastic IPs for the game NLB; with `domain` + `hosted_zone_id`: `game.<domain>` → the EIPs, an ACM certificate for `<domain>` and `www.<domain>`, and (with `website_alb_ready`) `<domain>`/`www` → the website's ALB |
| `github.tf` | The GitHub Actions OIDC provider and a role that can only push to the three ECR repositories, from a branch of the repositories in `github_repositories`. The site lists them (its `terraform.tfvars`, with each one's `github_oidc_subjects` prefix); with none listed, neither is created |
| `backup.tf` | Data Lifecycle Manager: a daily snapshot of the in-cluster MySQL volume, 7 kept |
| `rds.tf` | With `enable_rds`: MySQL 8.4 on RDS in the private subnets, reachable on 3306 from the nodes only; gp3 with storage autoscaling, automated backups (`db_backup_retention_days`, point-in-time restore), deletion protection and a final snapshot. The master password comes only from `TF_VAR_db_master_password` |
| `downloads.tf` | With `enable_launcher_downloads`: a private S3 bucket for the launcher builds, served over HTTPS by CloudFront (origin access control) at `https://<launcher_downloads_domain>/launchers/<file>`, no public bucket or domain needed |

Versions are pinned: Terraform ≥ 1.10, providers aws ~> 6.75, helm ~> 3.3, kubernetes ~> 3.6 (`.terraform.lock.hcl`
has the hashes for Linux and macOS), modules vpc 6.9.0, eks 21.30.2, eks-pod-identity 2.12.0, the Load Balancer
Controller chart 3.7.1, Kubernetes 1.37.

## What you need

- An AWS CLI profile with admin rights in the target account (`aws sts get-caller-identity --profile <p>`), and
  the AWS CLI v2 on the machine running terraform: the kubernetes and helm providers get their cluster token from
  `aws eks get-token` with that profile.
- Terraform ≥ 1.10, kubectl.
- Optional: a domain whose Route 53 hosted zone is in this account (for `game.<domain>` and HTTPS on the website).
  Without one, the realm uses an Elastic IP and the website has no certificate (its Ingress needs one: run it on
  HTTP by removing the certificate and redirect annotations, or skip the website on EKS).


### Before the first apply

Check the target account read-only first:

- **Elastic IP quota:** this stack needs 3 in the region (2 for the game NLB, 1 for the NAT gateway). Compare
  `aws ec2 describe-addresses` with the quota (Service Quotas, EC2, "EC2-VPC Elastic IPs", L-0263D0A3) and request an
  increase first if needed.
- **GitHub OIDC provider:** `create_github_oidc_provider` defaults to false and looks the existing one up
  (`aws iam list-open-id-connect-providers`); set it true only in an account that has none.
- **Network:** the VPC is 10.40.0.0/16; make sure it doesn't overlap a VPC you may peer with.
- **Tags:** `environment` and `platform` (defaults `dev`, `games`) plus Project / ManagedBy / Cluster, for cost reports.
- **Bucket Block Public Access:** where an organization policy denies `s3:PutBucketPublicAccessBlock` and the
  account-level block is already on (`aws s3control get-public-access-block`), set
  `manage_bucket_public_access_block = false`.
- **Trust:** the GitHub role lets Actions in `github_repositories` push to this stack's three ECR repositories only.
  Nothing is trusted by default: a site that builds its own images lists the repositories in its `terraform.tfvars`:

  ```hcl
  github_repositories  = ["you/ForeverCore"]
  github_oidc_subjects = { "you/ForeverCore" = "repo:you@<owner id>/ForeverCore@<repo id>" } # gh api repos/you/ForeverCore/actions/oidc/customization/sub
  ```

## Bring-up

```sh
cp terraform.tfvars.example terraform.tfvars   # aws_profile, and domain/hosted_zone_id if you have them
terraform init
terraform apply                                # ~15-20 min, mostly the EKS control plane
$(terraform output -raw kubeconfig_command)    # context "forever"
kubectl --context forever get nodes
```

Then, in order (details in `../k8s/README.md`, "AWS EKS"):

1. upload the extracted game data to `s3://<data_bucket>/data/` with your own profile (`aws s3 sync`, ~2 GB);
2. create the namespace, `forever-secrets` (passwords), `forever-certs` (server cert/key + CA cert) and the
   `mysql-init` / `overrides` ConfigMaps;
3. set the GitHub repository variables `AWS_ECR_PUSH_ROLE_ARN` = `github_actions_role_arn` and `AWS_ACCOUNT_ID` =
   `aws_account_id` in each repository of `github_repositories`; ForeverCore's Images workflow pushes the server images with each release,
   and ForeverLauncher's Website image workflow pushes `forever-web:<short SHA>` for every commit on its `main`;
4. `terraform output -raw eks_params_env > ../k8s/overlays/eks/params.env`, set the image registry and tag in the
   overlay, `kubectl --context forever apply -k ../k8s/overlays/eks`;
5. the website (ForeverLauncher `k8s/README.md`), then `website_alb_ready = true` and `terraform apply` again for
   its DNS records;
6. build the launcher with `FOREVER_SERVER_ADDRESS` = `terraform output -raw game_address`.

Outputs: `cluster_name`, `kubeconfig_command`, `aws_account_id`, `ecr_registry`, `ecr_repository_urls`,
`data_bucket`, `game_eip_public_ips`, `game_eip_allocation_ids`, `game_address`, `website_certificate_arn`,
`github_actions_role_arn`, `data_sync_role_arn`, `lb_controller_role_arn`, `ebs_csi_role_arn`, `eks_params_env`,
`db_endpoint` (with `enable_rds`: `DB_HOST` in `forever-env`), `launcher_downloads_bucket` and
`launcher_downloads_domain` (with `enable_launcher_downloads`: upload with `aws s3 cp <file> s3://<bucket>/launchers/`
and point the website's `LAUNCHER_*_URL` at the domain).

With `enable_rds`, run the one-off database setup (the five databases and the `trinity` user, the same SQL as
`../mysql-init/01-trinity.sh`) against `db_endpoint` as the master user, set `DB_HOST` to it, and leave the MySQL
StatefulSet out of the overlay.

## The game address

The NLB is created by the AWS Load Balancer Controller from the `game` Service, not by terraform, but it uses the two
Elastic IPs terraform allocated (one per public subnet, the `aws-load-balancer-eip-allocations` annotation). The
realm address (`PUBLIC_ADDRESS`) is `game.<domain>` (an A record with both EIPs) or, without a domain, the first EIP.
bnetserver accepts a host name in `auth.realmlist.address` and resolves it itself; see `../k8s/README.md`, "How the
realm address works", for the source references and the trade-off.

## Node sizing

`t4g.large` × 2 (arm64, 2 vCPU / 8 GiB each). The worldserver with ~220 bots uses ~3.8 GB, MySQL ~1 GB with its
512 MB buffer pool; with the system pods that is ~6 GiB, which one node's ~7 GiB allocatable would only just hold.
Two nodes leave room for a node replacement, keep the worldserver and MySQL on different nodes, and put one node in
each AZ. Per-pod requests and limits: `../k8s/README.md`, "Node sizing".

## Rough monthly cost (us-east-1, on-demand, always on)

| Item | Price | Per month |
|---|---|---|
| EKS control plane (standard support) | $0.10/h | $73.00 |
| 2 × t4g.large | 2 × $0.0672/h | $98.11 |
| NAT gateway | $0.045/h + $0.045/GB | $32.85 + traffic |
| NLB (game) | $0.0225/h + NLCU | ~$17-20 |
| ALB (website) | $0.0225/h + LCU | ~$18-22 |
| Public IPv4: 2 game EIPs, the NAT's, the ALB's 2 | 5 × $0.005/h | $18.25 |
| EBS gp3: node disks 2 × 40 GB, MySQL 20 GB, game data 20 GB | $0.08/GB | $9.60 |
| MySQL snapshots (incremental), S3 data (~2 GB), ECR images | | ~$2-4 |
| CloudWatch (control plane audit log), KMS key for Secrets | | ~$2-3 |
| Route 53 hosted zone (if you add one for this) | $0.50 | $0.50 |
| **Total** | | **~$270-290** + data transfer out |
| *Optional:* RDS db.t4g.medium, 20 GB gp3, 7-day backups | $0.065/h + $0.115/GB | ~$50 |
| *Optional:* launcher downloads (S3 + CloudFront) | per GB served | ~$0-2 for a small realm |

Data transfer out to players is $0.09/GB after the first 100 GB a month (free tier across the account). A game
session is light (tens of MB per player-hour), so a small realm stays in the free 100 GB. t4g CPU credits: sustained
use above the 30 % baseline adds $0.04 per vCPU-hour. Cheaper variants if it matters: drop the website's ALB (~$25
with its two IPs), or one t4g.xlarge instead of two t4g.large (same price, no headroom for a node replacement). The
control plane and the NAT gateway are the fixed floor (~$106).

## Teardown

1. Delete what Kubernetes created in AWS first, or `terraform destroy` stalls on the VPC (the NLB, the ALB and their
   security groups and ENIs are the controller's): `../k8s/README.md`, "Teardown".
2. Snapshot or dump MySQL if you want to keep accounts and characters (`../k8s/README.md`, "Backups"). On RDS,
   the destroy itself takes a final snapshot (`<name>-mysql-final`); deletion protection is lifted by step 3.
3. `allow_destroy_with_data = true` in `terraform.tfvars`, `terraform apply` (lets terraform empty the data bucket
   and the ECR repositories), then `terraform destroy`.
4. Left behind on purpose, still billed until you delete them: the retained MySQL EBS volume (`forever-backup=daily`,
   ~$1.60/month) and its DLM snapshots (deleting the DLM policy does not delete them). With `domain` set, the
   hosted zone stays (it is yours, not terraform's).

After the destroy nothing in this configuration costs anything. The Elastic IPs are released, so a rebuilt cluster
gets new addresses: update `game.<domain>` (terraform does) or rebuild the launcher if it was built with an IP.
