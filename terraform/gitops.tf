################################################################################
# GitOps: Argo CD keeps the cluster equal to git, Kargo moves versions (freight) through the stages. Off by default
# (enable_gitops); README, "Deploying with Argo CD and Kargo".
#
# All three run on Fargate, each namespace its own profile, so they take nothing from the game nodes. Fargate cannot use
# EKS Pod Identity (its agent is a DaemonSet), so Kargo reads ECR through an IRSA role instead.
# Fargate sizes a pod's VM from its requests (rounded up, plus 256Mi for the kubelet), so every container states them.
################################################################################

variable "enable_gitops" {
  description = "Install Argo CD, Kargo and cert-manager on Fargate"
  type        = bool
  default     = false
}

variable "argocd_chart_version" {
  description = "argo-helm's argo-cd chart"
  type        = string
  default     = "10.11.7"
}

variable "kargo_chart_version" {
  description = "Akuity's kargo chart (oci://ghcr.io/akuity/kargo-charts)"
  type        = string
  default     = "1.12.5"
}

variable "cert_manager_chart_version" {
  description = "Jetstack's cert-manager chart; Kargo's admission webhooks take their certificate from it"
  type        = string
  default     = "v1.21.3"
}

locals {
  gitops_namespaces = ["argocd", "kargo", "cert-manager"]
  gitops_fargate_profiles = {
    for ns in local.gitops_namespaces : ns => {
      name      = ns
      selectors = [{ namespace = ns }]
    }
  }
  # requests that fit Fargate's smallest VMs (0.25 vCPU / 0.5 GB, 0.5 vCPU / 1 GB) once its 256Mi is added
  small  = { requests = { cpu = "100m", memory = "200Mi" }, limits = { memory = "400Mi" } }
  medium = { requests = { cpu = "250m", memory = "700Mi" }, limits = { memory = "1500Mi" } }
}

# Fargate pods carry EKS's cluster security group, and the nodes take DNS only from their own: without this, Argo CD and
# Kargo cannot look up a Service (CoreDNS runs on the nodes)
resource "aws_vpc_security_group_ingress_rule" "fargate_dns" {
  for_each                     = var.enable_gitops ? toset(["tcp", "udp"]) : toset([])
  description                  = "DNS from Fargate pods (Argo CD, Kargo, cert-manager)"
  security_group_id            = module.eks.node_security_group_id
  referenced_security_group_id = module.eks.cluster_primary_security_group_id
  ip_protocol                  = each.key
  from_port                    = 53
  to_port                      = 53
}

resource "helm_release" "cert_manager" {
  count            = var.enable_gitops ? 1 : 0
  name             = "cert-manager"
  repository       = "oci://quay.io/jetstack/charts"
  chart            = "cert-manager"
  version          = var.cert_manager_chart_version
  namespace        = "cert-manager"
  create_namespace = true
  wait             = true

  values = [jsonencode({
    crds      = { enabled = true }
    resources = local.small
    # not the default 10250: on Fargate a pod shares its address with the kubelet, which has that port
    webhook         = { resources = local.small, securePort = 10260 }
    cainjector      = { resources = local.small }
    startupapicheck = { resources = local.small }
  })]

  depends_on = [module.eks]
}

resource "helm_release" "argocd" {
  count            = var.enable_gitops ? 1 : 0
  name             = "argocd"
  repository       = "https://argoproj.github.io/argo-helm"
  chart            = "argo-cd"
  version          = var.argocd_chart_version
  namespace        = "argocd"
  create_namespace = true
  wait             = true
  timeout          = 600

  values = [jsonencode({
    # no public endpoint: `kubectl port-forward` or Forever Control reach it with cluster credentials
    server         = { service = { type = "ClusterIP" }, resources = local.small }
    dex            = { enabled = false }
    controller     = { resources = local.medium }
    repoServer     = { resources = local.small }
    redis          = { resources = local.small }
    applicationSet = { resources = local.small }
    notifications  = { enabled = false }
    configs = {
      params = { "server.insecure" = true }
      # the site repo's overlays read this repo's files outside their own folder (versions.env, realms/)
      cm = { "kustomize.buildOptions" = "--load-restrictor LoadRestrictionsNone" }
    }
  })]

  depends_on = [module.eks]
}

resource "random_password" "kargo_admin" {
  count   = var.enable_gitops ? 1 : 0
  length  = 32
  special = false
}

resource "random_password" "kargo_signing_key" {
  count   = var.enable_gitops ? 1 : 0
  length  = 32
  special = false
}

# bcrypt() gives a new hash on every plan: keep the first one
resource "terraform_data" "kargo_admin_bcrypt" {
  count = var.enable_gitops ? 1 : 0
  input = bcrypt(random_password.kargo_admin[0].result)

  lifecycle {
    ignore_changes = [input]
  }
}

# Kargo's controller finds new image tags in ECR (Warehouses). IRSA, as Fargate has no Pod Identity agent.
resource "aws_iam_role" "kargo_controller" {
  count = var.enable_gitops ? 1 : 0
  name  = "${local.name}-kargo-controller"
  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { Federated = module.eks.oidc_provider_arn }
      Action    = "sts:AssumeRoleWithWebIdentity"
      Condition = {
        StringEquals = {
          "${module.eks.oidc_provider}:sub" = "system:serviceaccount:kargo:kargo-controller"
          "${module.eks.oidc_provider}:aud" = "sts.amazonaws.com"
        }
      }
    }]
  })
}

resource "aws_iam_role_policy" "kargo_ecr_read" {
  count = var.enable_gitops ? 1 : 0
  name  = "ecr-read"
  role  = aws_iam_role.kargo_controller[0].id
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      { Effect = "Allow", Action = ["ecr:GetAuthorizationToken"], Resource = "*" },
      {
        Effect   = "Allow"
        Action   = ["ecr:DescribeImages", "ecr:ListImages", "ecr:BatchGetImage", "ecr:GetDownloadUrlForLayer", "ecr:BatchCheckLayerAvailability"]
        Resource = "arn:aws:ecr:${var.region}:${data.aws_caller_identity.current.account_id}:repository/*"
      },
    ]
  })
}

resource "helm_release" "kargo" {
  count            = var.enable_gitops ? 1 : 0
  name             = "kargo"
  repository       = "oci://ghcr.io/akuity/kargo-charts"
  chart            = "kargo"
  version          = var.kargo_chart_version
  namespace        = "kargo"
  create_namespace = true
  wait             = true
  timeout          = 600

  values = [jsonencode({
    api = {
      adminAccount = {
        enabled         = true
        passwordHash    = terraform_data.kargo_admin_bcrypt[0].output
        tokenSigningKey = random_password.kargo_signing_key[0].result
      }
      # reached through `kubectl port-forward` only; Forever Control works with Kargo's resources through kubectl
      tls       = { enabled = false }
      rollouts  = { integrationEnabled = false }
      resources = local.small
    }
    controller = {
      serviceAccount = { iamRole = aws_iam_role.kargo_controller[0].arn }
      argocd         = { integrationEnabled = true, namespace = "argocd" }
      rollouts       = { integrationEnabled = false }
      resources      = local.medium
    }
    managementController   = { resources = local.small }
    webhooksServer         = { resources = local.small }
    externalWebhooksServer = { tls = { enabled = false } }
    garbageCollector = {
      maxRetainedPromotions = 20
      maxRetainedFreight    = 20
    }
  })]

  depends_on = [helm_release.cert_manager, helm_release.argocd]
}

output "kargo_admin_password" {
  description = "The Kargo admin account's password: terraform output -raw kargo_admin_password"
  value       = var.enable_gitops ? random_password.kargo_admin[0].result : null
  sensitive   = true
}
