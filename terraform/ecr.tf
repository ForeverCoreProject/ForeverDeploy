################################################################################
# ECR: the images that run in the cluster, built by GitHub Actions from their multi-stage Dockerfiles
################################################################################

locals {
  ecr_repositories = toset(concat(
    ["forever-trinitycore", "forever-bot-bridge", "forever-web"],
    # the upstream TrinityCore flavors (flavors/<flavor>/), each built by ForeverCore's "Upstream images" workflow into
    # its own repository: off until the flavor is wanted (README, "Flavors")
    var.enable_cata_classic ? ["trinitycore-cata-classic"] : [],
    var.enable_retail ? ["trinitycore-retail"] : [],
    var.enable_wotlk_classic ? ["trinitycore-wotlk-classic"] : [],
    var.enable_wotlk_335 ? ["trinitycore-wotlk-335"] : [],
  ))
}

resource "aws_ecr_repository" "this" {
  for_each = local.ecr_repositories

  name = each.value
  # tags are commit SHAs, but a re-run of the same commit must be able to push again
  image_tag_mutability = "MUTABLE"
  force_delete         = var.allow_destroy_with_data

  image_scanning_configuration {
    scan_on_push = true
  }

  encryption_configuration {
    encryption_type = "AES256"
  }
}

resource "aws_ecr_lifecycle_policy" "this" {
  for_each = aws_ecr_repository.this

  repository = each.value.name
  policy = jsonencode({
    rules = [
      {
        rulePriority = 1
        description  = "Untagged layers and manifests (the per-architecture images behind a re-pushed tag): 7 days"
        selection = {
          tagStatus   = "untagged"
          countType   = "sinceImagePushed"
          countUnit   = "days"
          countNumber = 7
        }
        action = { type = "expire" }
      },
      {
        rulePriority = 2
        description  = "Keep the last ${var.ecr_keep_images} tagged images"
        selection = {
          tagStatus   = "any"
          countType   = "imageCountMoreThan"
          countNumber = var.ecr_keep_images
        }
        action = { type = "expire" }
      },
    ]
  })
}
