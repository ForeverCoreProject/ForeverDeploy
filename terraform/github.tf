################################################################################
# GitHub Actions -> ECR with OIDC: no long-lived AWS keys in the repositories. The role can only push to (and read)
# the three ECR repositories, and only workflows running on a branch of the listed repositories can assume it (not
# pull_request runs, not other repositories). The repositories use GitHub's immutable OIDC subject, which names the
# owner and repository by id as well (github_oidc_subjects): a name-only subject never matches their tokens.
# Which repositories is the site's choice (its terraform.tfvars); with none listed, none of this is created.
################################################################################

locals {
  github_oidc_url = "https://token.actions.githubusercontent.com"
  github_push     = length(var.github_repositories) > 0
}

resource "aws_iam_openid_connect_provider" "github" {
  count = local.github_push && var.create_github_oidc_provider ? 1 : 0

  url            = local.github_oidc_url
  client_id_list = ["sts.amazonaws.com"]
}

data "aws_iam_openid_connect_provider" "github" {
  count = local.github_push && !var.create_github_oidc_provider ? 1 : 0
  url   = local.github_oidc_url
}

locals {
  github_oidc_provider_arn = !local.github_push ? "" : var.create_github_oidc_provider ? aws_iam_openid_connect_provider.github[0].arn : data.aws_iam_openid_connect_provider.github[0].arn
}

data "aws_iam_policy_document" "github_assume" {
  statement {
    actions = ["sts:AssumeRoleWithWebIdentity"]

    principals {
      type        = "Federated"
      identifiers = [local.github_oidc_provider_arn]
    }

    condition {
      test     = "StringEquals"
      variable = "token.actions.githubusercontent.com:aud"
      values   = ["sts.amazonaws.com"]
    }

    condition {
      test     = "StringLike"
      variable = "token.actions.githubusercontent.com:sub"
      values   = [for r in var.github_repositories : "${var.github_oidc_subjects[r]}:ref:refs/heads/*"]
    }
  }
}

resource "aws_iam_role" "github_ecr_push" {
  count = local.github_push ? 1 : 0

  name               = "${local.name}-github-ecr-push"
  description        = "GitHub Actions (${join(", ", var.github_repositories)}) pushing images to the ${local.name} ECR repositories"
  assume_role_policy = data.aws_iam_policy_document.github_assume.json
}

data "aws_iam_policy_document" "github_ecr_push" {
  statement {
    sid       = "Login"
    actions   = ["ecr:GetAuthorizationToken"]
    resources = ["*"]
  }

  statement {
    sid = "PushAndPull"
    actions = [
      "ecr:BatchCheckLayerAvailability",
      "ecr:BatchGetImage",
      "ecr:CompleteLayerUpload",
      "ecr:DescribeImages",
      "ecr:GetDownloadUrlForLayer",
      "ecr:InitiateLayerUpload",
      "ecr:PutImage",
      "ecr:UploadLayerPart",
    ]
    resources = [for r in aws_ecr_repository.this : r.arn]
  }
}

resource "aws_iam_role_policy" "github_ecr_push" {
  count = local.github_push ? 1 : 0

  name   = "ecr-push"
  role   = aws_iam_role.github_ecr_push[0].id
  policy = data.aws_iam_policy_document.github_ecr_push.json
}

# From before the role became optional (sites list their repositories)
moved {
  from = aws_iam_role.github_ecr_push
  to   = aws_iam_role.github_ecr_push[0]
}

moved {
  from = aws_iam_role_policy.github_ecr_push
  to   = aws_iam_role_policy.github_ecr_push[0]
}
