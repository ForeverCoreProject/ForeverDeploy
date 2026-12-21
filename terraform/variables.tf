variable "aws_profile" {
  description = "AWS CLI profile of the account to deploy into (~/.aws/config). Also used for the cluster tokens."
  type        = string
}

variable "region" {
  description = "AWS region."
  type        = string
  default     = "us-east-1"
}

variable "cluster_name" {
  description = "EKS cluster name; also the prefix of most other resource names."
  type        = string
  default     = "forever"
}

variable "kubernetes_version" {
  description = "EKS Kubernetes version (a version in standard support; upgrade one minor version at a time)."
  type        = string
  default     = "1.37"
}

variable "domain" {
  description = "Optional apex domain (e.g. example.com) in a Route 53 hosted zone of this account. When set together with hosted_zone_id: an ACM certificate for <domain> and www.<domain>, game.<domain> -> the game NLB's Elastic IPs, and (with website_alb_ready) <domain>/www.<domain> -> the website's ALB."
  type        = string
  default     = ""
}

variable "hosted_zone_id" {
  description = "Optional Route 53 hosted zone ID of var.domain."
  type        = string
  default     = ""
}

variable "website_alb_ready" {
  description = "Second apply, once the website's Ingress has created its ALB (named forever-web): point <domain> and www.<domain> at it. Needs domain and hosted_zone_id."
  type        = bool
  default     = false
}

variable "node_instance_type" {
  description = "Node instance type. t4g.large (2 vCPU, 8 GiB, arm64): worldserver with ~220 bots takes ~3.8 GB and MySQL ~1 GB, so two of these leave room for the system pods and a node drain. Must match node_ami_type's architecture."
  type        = string
  default     = "t4g.large"
}

variable "node_ami_type" {
  description = "EKS managed node group AMI type (AL2023_ARM_64_STANDARD for Graviton, AL2023_x86_64_STANDARD for x86)."
  type        = string
  default     = "AL2023_ARM_64_STANDARD"
}

variable "node_count" {
  description = "Number of nodes (fixed size: min = max = desired)."
  type        = number
  default     = 2
}

variable "node_disk_size_gb" {
  description = "Root volume of each node (container images; the server image is ~1.5 GB)."
  type        = number
  default     = 40
}

variable "gpu_node_instance_types" {
  description = "GPU node types in priority order: the node group launches the first one AWS has capacity for. g6.xlarge (one NVIDIA L4, 24 GB, 4 vCPU / 16 GiB, ~$0.80/hour) first; on 2026-12-13 us-east-1a/b had none, so g6.2xlarge (L4, 8 vCPU / 32 GiB, ~$0.98/hour) and g5.2xlarge (A10G 24 GB, ~$1.21/hour) follow. Each must be x86 (AL2023_x86_64_NVIDIA) and in the AWS organization's instance-type allowlist."
  type        = list(string)
  default     = ["g6.xlarge", "g6.2xlarge", "g5.2xlarge"]
}

variable "gpu_node_capacity_type" {
  description = "ON_DEMAND or SPOT. Spot is ~60% cheaper; when AWS reclaims the node the bots go quiet until a new one starts."
  type        = string
  default     = "ON_DEMAND"
}

variable "gpu_node_count" {
  description = "GPU nodes at creation, 0 or 1. Later changes are made by scaling the node group (the EKS module ignores desired_size after creation)."
  type        = number
  default     = 1
}

variable "gpu_node_disk_size_gb" {
  description = "Root volume of the GPU node: the NVIDIA AMI and the x86 Ollama image are larger than the arm64 ones (models live on their own volume)."
  type        = number
  default     = 80
}

variable "gpu_node_zone" {
  description = "The one availability zone the GPU node runs in: the zone of the bots' model volume (bot-chat-models, EBS, which cannot attach across zones). Empty: either zone, and a node roll may strand the volume (ForeverDeploy #64). Changing it replaces the GPU node group."
  type        = string
  default     = ""
}

variable "ecr_keep_images" {
  description = "Tagged images kept per ECR repository (older ones expire)."
  type        = number
  default     = 15
}

variable "github_repositories" {
  description = "GitHub repositories (owner/name) whose Actions may push to the ECR repositories, from any branch."
  type        = list(string)
  # The projects are moving to the TrinityForeverCore organization. A move changes the owner id in a repository's
  # immutable subject, so the new subjects are trusted before the move and the old ones are dropped after it.
  # blairham/ForeverCore stays while the realms still build from it.
  default = [
    "blairham/ForeverCore",
    "blairham/ForeverLauncher",
    "TrinityForeverCore/ForeverCore",
    "TrinityForeverCore/ForeverLauncher",
    "TrinityForeverCore/BotBridge",
  ]
}

variable "github_oidc_subjects" {
  description = "Each repository's OIDC subject prefix (its tokens' sub before \":ref:...\"). The repositories use the immutable subject, with owner and repository ids: gh api repos/<repo>/actions/oidc/customization/sub, field sub_claim_prefix."
  type        = map(string)
  default = {
    "blairham/ForeverCore"               = "repo:blairham@5043780/ForeverCore@1493187857"
    "blairham/ForeverLauncher"           = "repo:blairham@5043780/ForeverLauncher@1495311160"
    "TrinityForeverCore/ForeverCore"     = "repo:TrinityForeverCore@371947845/ForeverCore@1505930481"
    "TrinityForeverCore/ForeverLauncher" = "repo:TrinityForeverCore@371947845/ForeverLauncher@1495311160" # the same repository id after the move
    "TrinityForeverCore/BotBridge"       = "repo:TrinityForeverCore@371947845/BotBridge@1505966629"
  }
}

variable "create_github_oidc_provider" {
  description = "Create the account's GitHub Actions OIDC provider (token.actions.githubusercontent.com). False (default) looks up the existing one: accounts that already use GitHub Actions usually have it, and an account holds only one per URL. True only for an account without one."
  type        = bool
  default     = false
}

variable "manage_bucket_public_access_block" {
  description = "Set the data bucket's own S3 Block Public Access. False where an organization policy (SCP) denies s3:PutBucketPublicAccessBlock and the account-level Block Public Access is on (check with aws s3control get-public-access-block)."
  type        = bool
  default     = true
}

variable "enable_launcher_downloads" {
  description = "Create a private S3 bucket for the launcher downloads, served over HTTPS by a CloudFront distribution (downloads.tf). The website's LAUNCHER_*_URL then point at https://<launcher_downloads_domain>/launchers/<file>."
  type        = bool
  default     = false
}

variable "enable_rds" {
  description = "Run MySQL on RDS (rds.tf) instead of the in-cluster StatefulSet. Needs db_master_password."
  type        = bool
  default     = false
}

variable "db_master_password" {
  description = "RDS master (admin) password, for the one-off database setup only. Pass it as TF_VAR_db_master_password, never in a file in git."
  type        = string
  default     = null
  sensitive   = true
}

variable "db_instance_class" {
  description = "RDS instance class. db.t4g.medium: 2 vCPU, 4 GiB (the in-cluster MySQL used ~1 GB with a 512 MB buffer pool)."
  type        = string
  default     = "db.t4g.medium"
}

variable "db_engine_version" {
  description = "RDS MySQL version (8.4 LTS; 8.0 is past standard support and bills Extended Support)."
  type        = string
  default     = "8.4"
}

variable "db_storage_gb" {
  description = "RDS gp3 storage in GB (autoscaling up to 5x)."
  type        = number
  default     = 20
}

variable "db_backup_retention_days" {
  description = "RDS automated backup retention (point-in-time restore window), in days."
  type        = number
  default     = 7
}

variable "mysql_snapshot_retention" {
  description = "Daily EBS snapshots of the MySQL volume to keep (Data Lifecycle Manager)."
  type        = number
  default     = 7
}

variable "allow_destroy_with_data" {
  description = "Let terraform destroy delete a non-empty data bucket and ECR repositories with images in them. Leave false until you mean to tear everything down."
  type        = bool
  default     = false
}

variable "environment" {
  description = "Environment tag (resources are tagged Project / Environment / ManagedBy / Platform / Cluster)."
  type        = string
  default     = "dev"
}

variable "platform" {
  description = "Platform tag: groups this stack in cost reports."
  type        = string
  default     = "games"
}

variable "tags" {
  description = "Extra tags for every resource."
  type        = map(string)
  default     = {}
}

variable "enable_cata_classic" {
  description = "Create the ECR repository for the cata-classic flavor's image (flavors/cata-classic). Off until the flavor is wanted."
  type        = bool
  default     = false
}

variable "enable_retail" {
  description = "Create the ECR repository for the retail flavor's image (flavors/retail, TrinityCore master). Off until the flavor is wanted."
  type        = bool
  default     = false
}

variable "enable_wotlk_classic" {
  description = "Create the ECR repository for the wotlk-classic flavor's image (flavors/wotlk-classic). Off until the flavor is wanted."
  type        = bool
  default     = false
}

variable "enable_wotlk_335" {
  description = "Create the ECR repository for the wotlk-335 flavor's image (flavors/wotlk-335, TrinityCore 3.3.5). Off until the flavor is wanted."
  type        = bool
  default     = false
}

variable "flavor_data_groups" {
  description = "The realm groups of upstream flavors that copy game data from the data bucket: namespace = the flavor's DATA_PREFIX (flavors/<flavor>/deploy.env), e.g. { \"wow-retail\" = \"data-retail\" }. Each gets read access to its prefix for its game-data-sync service account. Empty: only forever's groups and data/."
  type        = map(string)
  default     = {}

  validation {
    condition     = alltrue([for g, p in var.flavor_data_groups : can(regex("^[a-z][a-z0-9-]*$", g)) && can(regex("^[a-z0-9][a-z0-9._-]*$", p)) && p != "data"])
    error_message = "flavor_data_groups maps a realm group's namespace to its flavor's own data prefix (not data, which is forever's)."
  }
}

variable "enable_https_edge" {
  description = "HTTPS without a domain (edge.tf): CloudFront in front of the website and the admin page, on *.cloudfront.net names. Also makes the admin ALB's security group (output admin_alb_security_group, SITE_ADMIN_ALB_SG)."
  type        = bool
  default     = false
}

variable "admin_alb_ready" {
  description = "Set once Argo CD has made the admin page's internal ALB (forever-admin): makes its CloudFront VPC origin and distribution."
  type        = bool
  default     = false
}

variable "admin_allowed_cidrs" {
  description = "IPv4 networks that may open the admin page through CloudFront (e.g. [\"203.0.113.7/32\"]); empty: anyone, behind the sign-in and its authenticator."
  type        = list(string)
  default     = []

  validation {
    condition     = alltrue([for c in var.admin_allowed_cidrs : can(cidrhost(c, 0)) && !strcontains(c, ":")])
    error_message = "admin_allowed_cidrs takes IPv4 networks such as 203.0.113.7/32."
  }
}

variable "web_origin_secret" {
  description = "Secret CloudFront sends to the website as x-forever-origin (edge.tf), so the website believes x-forever-viewer only from CloudFront: secrets.env's WEB_ORIGIN_SECRET, also CLIENT_IP_SECRET in forever-web-secrets (make web-origin-secret). Empty: no header, and the website counts sign-ups by X-Forwarded-For."
  type        = string
  default     = ""
  sensitive   = true
}

variable "live_group" {
  description = "The live realm group's namespace (site.env SITE_LIVE_GROUP, site.defaults.env otherwise; the Makefile passes it)."
  type        = string
  default     = "wow-forever-live"
}

variable "ptr_group" {
  description = "The PTR realm group's namespace (site.env SITE_PTR_GROUP, site.defaults.env otherwise; the Makefile passes it)."
  type        = string
  default     = "wow-forever-ptr"
}
