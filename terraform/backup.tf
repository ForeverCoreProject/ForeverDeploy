################################################################################
# Backups: a daily EBS snapshot of the MySQL volume (accounts, characters, the bots' database), kept
# var.mysql_snapshot_retention days. Data Lifecycle Manager rather than AWS Backup or a mysqldump CronJob: no vault, no
# extra pod, image or IAM role in the cluster; it picks up the volume by the tag the gp3-mysql StorageClass puts on it.
# Snapshots are crash-consistent, which InnoDB recovers from like a power cut. Restore: a new volume from the snapshot.
################################################################################

locals {
  backup_tag_key   = "forever-backup"
  backup_tag_value = "daily"
}

data "aws_iam_policy_document" "dlm_assume" {
  statement {
    actions = ["sts:AssumeRole"]

    principals {
      type        = "Service"
      identifiers = ["dlm.amazonaws.com"]
    }
  }
}

resource "aws_iam_role" "dlm" {
  name               = "${local.name}-dlm"
  assume_role_policy = data.aws_iam_policy_document.dlm_assume.json
}

resource "aws_iam_role_policy_attachment" "dlm" {
  role       = aws_iam_role.dlm.name
  policy_arn = "arn:aws:iam::aws:policy/service-role/AWSDataLifecycleManagerServiceRole"
}

resource "aws_dlm_lifecycle_policy" "mysql" {
  description        = "${local.name} daily snapshots of the MySQL volume"
  execution_role_arn = aws_iam_role.dlm.arn
  state              = "ENABLED"

  policy_details {
    resource_types = ["VOLUME"]
    target_tags = {
      (local.backup_tag_key) = local.backup_tag_value
    }

    schedule {
      name      = "daily"
      copy_tags = true

      create_rule {
        interval      = 24
        interval_unit = "HOURS"
        times         = ["05:00"]
      }

      retain_rule {
        count = var.mysql_snapshot_retention
      }
    }
  }
}
