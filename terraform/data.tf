################################################################################
# Game data: dbc/maps/vmaps/mmaps extracted from the game client (~2 GB). Derived from the client, so it is never put
# in an image or anywhere public: a private, encrypted bucket that only the game-data-sync pod can read.
################################################################################

resource "aws_s3_bucket" "data" {
  bucket_prefix = "${local.name}-data-"
  force_destroy = var.allow_destroy_with_data
}

# Skipped with manage_bucket_public_access_block = false where an organization policy denies setting it per bucket and
# the account-level block already covers every bucket.
resource "aws_s3_bucket_public_access_block" "data" {
  count = var.manage_bucket_public_access_block ? 1 : 0

  bucket = aws_s3_bucket.data.id

  block_public_acls       = true
  block_public_policy     = true
  ignore_public_acls      = true
  restrict_public_buckets = true
}

resource "aws_s3_bucket_ownership_controls" "data" {
  bucket = aws_s3_bucket.data.id

  rule {
    object_ownership = "BucketOwnerEnforced"
  }
}

resource "aws_s3_bucket_server_side_encryption_configuration" "data" {
  bucket = aws_s3_bucket.data.id

  rule {
    apply_server_side_encryption_by_default {
      sse_algorithm = "AES256"
    }
    bucket_key_enabled = true
  }
}

data "aws_iam_policy_document" "data_bucket" {
  statement {
    sid       = "DenyInsecureTransport"
    effect    = "Deny"
    actions   = ["s3:*"]
    resources = [aws_s3_bucket.data.arn, "${aws_s3_bucket.data.arn}/*"]

    principals {
      type        = "*"
      identifiers = ["*"]
    }

    condition {
      test     = "Bool"
      variable = "aws:SecureTransport"
      values   = ["false"]
    }
  }
}

resource "aws_s3_bucket_policy" "data" {
  bucket = aws_s3_bucket.data.id
  policy = data.aws_iam_policy_document.data_bucket.json

  depends_on = [aws_s3_bucket_public_access_block.data]
}

# Read-only on data/ for the service account game-data-sync of each realm namespace, and on its own prefix for each
# upstream flavor's realm group (flavor_data_groups). The game server pods themselves get no AWS credentials.
module "data_sync_pod_identity" {
  source  = "terraform-aws-modules/eks-pod-identity/aws"
  version = "2.12.0"

  name = "${local.name}-game-data-sync"

  attach_custom_policy = true
  policy_statements = [
    {
      sid       = "ListDataPrefix"
      actions   = ["s3:ListBucket"]
      resources = [aws_s3_bucket.data.arn]
      condition = [{
        test     = "StringLike"
        variable = "s3:prefix"
        values   = concat(["data", "data/*"], flatten([for p in local.flavor_data_prefixes : [p, "${p}/*"]]))
      }]
    },
    {
      sid       = "ReadData"
      actions   = ["s3:GetObject"]
      resources = concat(["${aws_s3_bucket.data.arn}/data/*"], [for p in local.flavor_data_prefixes : "${aws_s3_bucket.data.arn}/${p}/*"])
    },
  ]

  # forever: the first realm, until it moves to the live group (make realm-move); then each realm group's namespace.
  # The keys keep their first names: a renamed key would replace the association.
  associations = merge({
    game_data_sync = {
      cluster_name    = module.eks.cluster_name
      namespace       = "forever"
      service_account = "game-data-sync"
    }
    game_data_sync_wow_forever_live = {
      cluster_name    = module.eks.cluster_name
      namespace       = var.live_group
      service_account = "game-data-sync"
    }
    game_data_sync_wow_forever_ptr = {
      cluster_name    = module.eks.cluster_name
      namespace       = var.ptr_group
      service_account = "game-data-sync"
    }
    }, {
    # an upstream flavor's realm groups (flavor_data_groups), each reading its flavor's own prefix
    for g, _ in var.flavor_data_groups : "game_data_sync_${replace(g, "-", "_")}" => {
      cluster_name    = module.eks.cluster_name
      namespace       = g
      service_account = "game-data-sync"
    }
  })
}

# The data prefixes of the upstream flavors' realm groups (variables.tf, flavor_data_groups), once each
locals {
  flavor_data_prefixes = distinct(values(var.flavor_data_groups))
}
