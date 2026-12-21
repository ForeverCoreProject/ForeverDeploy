locals {
  name = var.cluster_name
  tags = merge({ Project = "forever", Environment = var.environment, Platform = var.platform, ManagedBy = "terraform", Cluster = var.cluster_name }, var.tags)

  # Two AZs: the NLB gets one public subnet and one Elastic IP in each
  azs = slice(data.aws_availability_zones.available.names, 0, 2)

  vpc_cidr = "10.40.0.0/16"
}

data "aws_availability_zones" "available" {
  filter {
    name   = "opt-in-status"
    values = ["opt-in-not-required"]
  }
}

data "aws_caller_identity" "current" {}

################################################################################
# Network: 2 AZs, public subnets for the load balancers, private subnets for the nodes, one NAT gateway
################################################################################

module "vpc" {
  source  = "terraform-aws-modules/vpc/aws"
  version = "6.9.0"

  name = local.name
  cidr = local.vpc_cidr
  azs  = local.azs

  private_subnets = [for i, _ in local.azs : cidrsubnet(local.vpc_cidr, 4, i)]      # 10.40.0.0/20, 10.40.16.0/20
  public_subnets  = [for i, _ in local.azs : cidrsubnet(local.vpc_cidr, 8, 48 + i)] # 10.40.48.0/24, 10.40.49.0/24

  # One NAT gateway for both AZs: the nodes only need it to pull public images and reach AWS APIs; the game traffic
  # comes in and goes back through the NLB, never through NAT.
  enable_nat_gateway   = true
  single_nat_gateway   = true
  enable_dns_hostnames = true

  # Where the AWS Load Balancer Controller puts internet-facing (NLB, ALB) and internal load balancers
  public_subnet_tags  = { "kubernetes.io/role/elb" = 1 }
  private_subnet_tags = { "kubernetes.io/role/internal-elb" = 1 }
}

################################################################################
# EKS
################################################################################

module "eks" {
  source  = "terraform-aws-modules/eks/aws"
  version = "21.30.2"

  name               = local.name
  kubernetes_version = var.kubernetes_version

  # kubectl from your machine; the API still requires an IAM identity with an access entry
  endpoint_public_access                   = true
  enable_cluster_creator_admin_permissions = true

  # Only the audit log (who did what to the cluster), kept a month: the api/authenticator logs cost more in CloudWatch
  # ingestion than they are worth on a one-person cluster. The module's KMS key (~$1/month) encrypts the Secrets.
  enabled_log_types                      = ["audit"]
  cloudwatch_log_group_retention_in_days = 30

  vpc_id     = module.vpc.vpc_id
  subnet_ids = module.vpc.private_subnets

  addons = {
    vpc-cni = {
      before_compute = true
    }
    eks-pod-identity-agent = {
      before_compute = true
    }
    kube-proxy = {}
    coredns    = {}
    # kubectl top and the Horizontal Pod Autoscaler's resource metrics
    metrics-server = {}
    aws-ebs-csi-driver = {
      pod_identity_association = [{
        role_arn        = module.ebs_csi_pod_identity.iam_role_arn
        service_account = "ebs-csi-controller-sa"
      }]
    }
  }

  # Argo CD, Kargo and cert-manager on Fargate (gitops.tf): off the game nodes, which are full
  fargate_profiles = var.enable_gitops ? local.gitops_fargate_profiles : {}

  eks_managed_node_groups = {
    default = {
      ami_type       = var.node_ami_type
      instance_types = [var.node_instance_type]

      min_size     = var.node_count
      max_size     = var.node_count
      desired_size = var.node_count

      block_device_mappings = local.node_root_volume
    }

    # The bots' chat model on a GPU. On CPU a 12B model reads a ~600-token prompt at ~19 tokens/s, so every reply
    # takes 30-60 s and the bot bridge gives up at 20 s; an L4 answers in a few seconds. x86 with NVIDIA's AL2023 AMI
    # (driver and container toolkit included); the device plugin in gpu.tf advertises nvidia.com/gpu. The taint keeps
    # everything but the model off this node. max_size 1 with min 0 lets it be scaled to 0 when the server is idle.
    # On-demand node groups launch the first type with capacity, in list order (EKS's "prioritized" strategy).
    gpu = {
      ami_type       = "AL2023_x86_64_NVIDIA"
      instance_types = var.gpu_node_instance_types
      capacity_type  = var.gpu_node_capacity_type

      min_size     = 0
      max_size     = 1
      desired_size = var.gpu_node_count

      # One zone, the model volume's: a replacement in the other zone could not attach it (#64)
      subnet_ids = var.gpu_node_zone == "" ? module.vpc.private_subnets : [module.vpc.private_subnets[index(local.azs, var.gpu_node_zone)]]

      labels = { "forever/workload" = "gpu" }
      taints = {
        gpu = { key = "nvidia.com/gpu", value = "true", effect = "NO_SCHEDULE" }
      }

      block_device_mappings = {
        xvda = merge(local.node_root_volume.xvda, {
          ebs = merge(local.node_root_volume.xvda.ebs, { volume_size = var.gpu_node_disk_size_gb })
        })
      }
    }
  }
}

locals {
  node_root_volume = {
    xvda = {
      device_name = "/dev/xvda"
      ebs = {
        volume_size           = var.node_disk_size_gb
        volume_type           = "gp3"
        encrypted             = true
        delete_on_termination = true
      }
    }
  }
}

################################################################################
# Pod Identity roles (the eks-pod-identity-agent add-on hands them to the pods of one service account)
################################################################################

module "ebs_csi_pod_identity" {
  source  = "terraform-aws-modules/eks-pod-identity/aws"
  version = "2.12.0"

  name = "${local.name}-ebs-csi"

  attach_aws_ebs_csi_policy = true
  # the association is made by the aws-ebs-csi-driver add-on above
}

module "lb_controller_pod_identity" {
  source  = "terraform-aws-modules/eks-pod-identity/aws"
  version = "2.12.0"

  name = "${local.name}-aws-lb-controller"

  attach_aws_lb_controller_policy = true

  associations = {
    controller = {
      cluster_name    = module.eks.cluster_name
      namespace       = "kube-system"
      service_account = "aws-load-balancer-controller"
    }
  }
}

################################################################################
# AWS Load Balancer Controller: the game NLB (Service type LoadBalancer) and the website ALB (Ingress)
################################################################################

resource "helm_release" "aws_load_balancer_controller" {
  name       = "aws-load-balancer-controller"
  namespace  = "kube-system"
  repository = "https://aws.github.io/eks-charts"
  chart      = "aws-load-balancer-controller"
  version    = "3.7.1"

  values = [yamlencode({
    clusterName = module.eks.cluster_name
    # given explicitly: the nodes' IMDS hop limit is 1, so the controller's pods cannot look these up themselves
    region = var.region
    vpcId  = module.vpc.vpc_id
    serviceAccount = {
      create = true
      name   = "aws-load-balancer-controller"
    }
  })]

  depends_on = [
    module.eks,
    module.lb_controller_pod_identity,
  ]
}

################################################################################
# Storage classes (EBS CSI): gp3 by default, and a retained, snapshot-tagged one for MySQL
################################################################################

resource "kubernetes_storage_class_v1" "gp3" {
  metadata {
    name = "gp3"
    annotations = {
      "storageclass.kubernetes.io/is-default-class" = "true"
    }
  }

  storage_provisioner    = "ebs.csi.aws.com"
  reclaim_policy         = "Delete"
  volume_binding_mode    = "WaitForFirstConsumer"
  allow_volume_expansion = true

  parameters = {
    type      = "gp3"
    encrypted = "true"
  }

  depends_on = [module.eks]
}

# The MySQL volume: kept when its claim is deleted (Retain), and tagged so the DLM policy (backup.tf) snapshots it daily
resource "kubernetes_storage_class_v1" "gp3_mysql" {
  metadata {
    name = "gp3-mysql"
  }

  storage_provisioner    = "ebs.csi.aws.com"
  reclaim_policy         = "Retain"
  volume_binding_mode    = "WaitForFirstConsumer"
  allow_volume_expansion = true

  parameters = {
    type                        = "gp3"
    encrypted                   = "true"
    tagSpecification_1          = "${local.backup_tag_key}=${local.backup_tag_value}"
    tagSpecification_2          = "Cluster=${local.name}"
    "csi.storage.k8s.io/fstype" = "ext4"
  }

  depends_on = [module.eks]
}
