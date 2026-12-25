################################################################################
# Game address: two Elastic IPs, one per public subnet, handed to the NLB by the "game" Service's
# aws-load-balancer-eip-allocations annotation (k8s/login/game-lb.yaml). They outlive the NLB, so the realm address and the
# launchers built with it stay valid when the Service or the whole cluster is recreated.
################################################################################

resource "aws_eip" "game" {
  count  = length(local.azs)
  domain = "vpc"

  tags = {
    Name = "${local.name}-game-${local.azs[count.index]}"
  }
}

################################################################################
# Optional DNS (domain + hosted_zone_id): game.<domain> -> the Elastic IPs, an ACM certificate for the website, and
# (website_alb_ready) <domain>/www.<domain> -> the website's ALB
################################################################################

locals {
  dns_enabled = var.domain != "" && var.hosted_zone_id != ""
  game_host   = local.dns_enabled ? "game.${var.domain}" : ""
  # What bnetserver tells clients (auth.realmlist.address) and what the launcher is built with. A host name works
  # (bnetserver and worldserver resolve it, src/server/shared/Realm/RealmList.cpp); without a domain, the first EIP.
  game_address = local.dns_enabled ? local.game_host : aws_eip.game[0].public_ip
}

check "dns_inputs" {
  assert {
    condition     = (var.domain == "") == (var.hosted_zone_id == "")
    error_message = "Set both domain and hosted_zone_id, or neither: with only one of them no DNS records or certificate are created."
  }
}

resource "aws_route53_record" "game" {
  count = local.dns_enabled ? 1 : 0

  zone_id = var.hosted_zone_id
  name    = local.game_host
  type    = "A"
  ttl     = 300
  records = aws_eip.game[*].public_ip
}

resource "aws_acm_certificate" "web" {
  count = local.dns_enabled ? 1 : 0

  domain_name               = var.domain
  subject_alternative_names = ["www.${var.domain}"]
  validation_method         = "DNS"

  lifecycle {
    create_before_destroy = true
  }
}

resource "aws_route53_record" "web_validation" {
  for_each = local.dns_enabled ? {
    for o in aws_acm_certificate.web[0].domain_validation_options : o.domain_name => {
      name   = o.resource_record_name
      type   = o.resource_record_type
      record = o.resource_record_value
    }
  } : {}

  zone_id         = var.hosted_zone_id
  name            = each.value.name
  type            = each.value.type
  ttl             = 300
  records         = [each.value.record]
  allow_overwrite = true
}

resource "aws_acm_certificate_validation" "web" {
  count = local.dns_enabled ? 1 : 0

  certificate_arn         = aws_acm_certificate.web[0].arn
  validation_record_fqdns = [for r in aws_route53_record.web_validation : r.fqdn]
}

# The ALB belongs to the website's Ingress (ForeverLauncher k8s/), which names it forever-web; it exists
# only after that Ingress is applied, hence the second apply with website_alb_ready = true.
data "aws_lb" "web" {
  count = local.dns_enabled && var.website_alb_ready ? 1 : 0
  name  = "forever-web"
}

resource "aws_route53_record" "web" {
  for_each = local.dns_enabled && var.website_alb_ready ? toset([var.domain, "www.${var.domain}"]) : toset([])

  zone_id = var.hosted_zone_id
  name    = each.value
  type    = "A"

  alias {
    name                   = data.aws_lb.web[0].dns_name
    zone_id                = data.aws_lb.web[0].zone_id
    evaluate_target_health = true
  }
}
