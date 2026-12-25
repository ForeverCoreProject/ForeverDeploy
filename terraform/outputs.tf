output "cluster_name" {
  value = module.eks.cluster_name
}

output "kubeconfig_command" {
  description = "Adds the cluster to ~/.kube/config (context name: the cluster ARN, aliased to the cluster name)."
  value       = "aws eks update-kubeconfig --name ${module.eks.cluster_name} --region ${var.region} --profile ${var.aws_profile} --alias ${module.eks.cluster_name}"
}

output "aws_account_id" {
  value = data.aws_caller_identity.current.account_id
}

output "ecr_registry" {
  value = "${data.aws_caller_identity.current.account_id}.dkr.ecr.${var.region}.amazonaws.com"
}

output "ecr_repository_urls" {
  value = { for k, r in aws_ecr_repository.this : k => r.repository_url }
}

output "data_bucket" {
  description = "Upload the extracted data/ folder to s3://<this>/data/."
  value       = aws_s3_bucket.data.id
}

output "game_eip_public_ips" {
  value = aws_eip.game[*].public_ip
}

output "game_eip_allocation_ids" {
  value = aws_eip.game[*].allocation_id
}

output "game_address" {
  description = "PUBLIC_ADDRESS for the realm and FOREVER_SERVER_ADDRESS for the launcher: game.<domain>, or the first Elastic IP without a domain."
  value       = local.game_address
}

output "website_certificate_arn" {
  description = "ACM certificate for the website's Ingress (empty without a domain)."
  value       = local.dns_enabled ? aws_acm_certificate_validation.web[0].certificate_arn : ""
}

output "github_actions_role_arn" {
  description = "Repository variable AWS_ECR_PUSH_ROLE_ARN in each repository of github_repositories (empty with none listed)."
  value       = local.github_push ? aws_iam_role.github_ecr_push[0].arn : ""
}

output "data_sync_role_arn" {
  value = module.data_sync_pod_identity.iam_role_arn
}

output "lb_controller_role_arn" {
  value = module.lb_controller_pod_identity.iam_role_arn
}

output "ebs_csi_role_arn" {
  value = module.ebs_csi_pod_identity.iam_role_arn
}

output "eks_params_env" {
  description = "The login's address, its Elastic IPs and the data bucket, as site.env's SITE_PUBLIC_ADDRESS, SITE_GAME_EIP_ALLOCATIONS and SITE_DATA_BUCKET take them."
  value       = <<-EOT
    PUBLIC_ADDRESS=${local.game_address}
    GAME_EIP_ALLOCATIONS=${join(",", aws_eip.game[*].allocation_id)}
    DATA_BUCKET=${aws_s3_bucket.data.id}
  EOT
}

output "launcher_downloads_bucket" {
  description = "Bucket for the launcher downloads (upload to its launchers/ prefix); empty unless enable_launcher_downloads."
  value       = var.enable_launcher_downloads ? aws_s3_bucket.downloads[0].bucket : ""
}

output "launcher_downloads_domain" {
  description = "CloudFront domain serving the launcher downloads: https://<this>/launchers/<file>; empty unless enable_launcher_downloads."
  value       = var.enable_launcher_downloads ? aws_cloudfront_distribution.downloads[0].domain_name : ""
}

output "db_endpoint" {
  description = "RDS MySQL host name (DB_HOST in forever-env); empty unless enable_rds."
  value       = var.enable_rds ? aws_db_instance.mysql[0].address : ""
}

output "website_https_url" {
  description = "The website over HTTPS through CloudFront (enable_https_edge)."
  value       = var.enable_https_edge ? "https://${aws_cloudfront_distribution.web[0].domain_name}" : null
}

output "admin_https_url" {
  description = "The admin page over HTTPS through CloudFront (enable_https_edge and admin_alb_ready)."
  value       = local.admin_edge ? "https://${aws_cloudfront_distribution.admin[0].domain_name}" : null
}

output "admin_alb_security_group" {
  description = "SITE_ADMIN_ALB_SG in site.env: the admin page's internal ALB uses it (k8s/admin)."
  value       = var.enable_https_edge ? aws_security_group.admin_alb[0].id : null
}
