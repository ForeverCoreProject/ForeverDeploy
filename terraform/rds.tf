################################################################################
# MySQL on RDS (optional, enable_rds): replaces the in-cluster MySQL StatefulSet. Private subnets only, reachable on
# 3306 from the cluster's nodes (pods use the node security group with the VPC CNI). Automated backups with
# point-in-time restore, deletion protection and a final snapshot, so the accounts and characters outlive the cluster.
#
# The master user is only for the one-off setup (the same SQL as ../mysql-init/01-trinity.sh: the five databases and
# the trinity user); the game connects as trinity. Pass the master password from outside, never in a file in git:
#   TF_VAR_db_master_password=... terraform apply
################################################################################

resource "aws_db_subnet_group" "mysql" {
  count = var.enable_rds ? 1 : 0

  name       = "${local.name}-mysql"
  subnet_ids = module.vpc.private_subnets
}

resource "aws_security_group" "mysql" {
  count = var.enable_rds ? 1 : 0

  name        = "${local.name}-mysql"
  description = "MySQL from the ${local.name} cluster nodes"
  vpc_id      = module.vpc.vpc_id
}

resource "aws_vpc_security_group_ingress_rule" "mysql_from_nodes" {
  count = var.enable_rds ? 1 : 0

  security_group_id            = aws_security_group.mysql[0].id
  referenced_security_group_id = module.eks.node_security_group_id
  ip_protocol                  = "tcp"
  from_port                    = 3306
  to_port                      = 3306
  description                  = "MySQL from the cluster nodes and their pods"
}

# TrinityCore's SQL can create triggers; with binary logging on (automated backups) RDS needs this to allow it without
# SUPER. The world import sends large multi-row INSERTs.
resource "aws_db_parameter_group" "mysql" {
  count = var.enable_rds ? 1 : 0

  name   = "${local.name}-mysql84"
  family = "mysql8.4"

  parameter {
    name  = "log_bin_trust_function_creators"
    value = "1"
  }

  parameter {
    name  = "max_allowed_packet"
    value = "268435456"
  }
}

resource "aws_db_instance" "mysql" {
  count = var.enable_rds ? 1 : 0

  identifier     = "${local.name}-mysql"
  engine         = "mysql"
  engine_version = var.db_engine_version
  instance_class = var.db_instance_class

  allocated_storage     = var.db_storage_gb
  max_allocated_storage = var.db_storage_gb * 5
  storage_type          = "gp3"
  storage_encrypted     = true

  username = "admin"
  password = var.db_master_password

  db_subnet_group_name   = aws_db_subnet_group.mysql[0].name
  vpc_security_group_ids = [aws_security_group.mysql[0].id]
  parameter_group_name   = aws_db_parameter_group.mysql[0].name
  publicly_accessible    = false
  multi_az               = false

  backup_retention_period    = var.db_backup_retention_days
  backup_window              = "08:00-09:00"
  maintenance_window         = "sun:09:30-sun:10:30"
  auto_minor_version_upgrade = true
  copy_tags_to_snapshot      = true

  deletion_protection       = !var.allow_destroy_with_data
  skip_final_snapshot       = false
  final_snapshot_identifier = "${local.name}-mysql-final"
}
