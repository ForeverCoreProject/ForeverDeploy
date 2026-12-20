################################################################################
# HTTPS without a domain (enable_https_edge): CloudFront in front of the website and the admin page, on the
# distributions' own *.cloudfront.net names and AWS's certificate. A stopgap until a domain (dns.tf) gives the ALBs
# certificates of their own.
#
# Website: CloudFront -> the public forever-web ALB over HTTP. Launchers built with the ALB's http:// address keep
# working; browsers get https://<website_https_domain>.
# Admin page: CloudFront -> a VPC origin -> the internal forever-admin ALB (k8s/admin's Ingress), whose security group
# admits CloudFront alone: the page is not on the internet any other way. admin_allowed_cidrs limits it further.
#
# Two applies, like the website's DNS: the first makes the admin ALB's security group (SITE_ADMIN_ALB_SG in site.env,
# for the Ingress); once Argo CD has made that ALB, admin_alb_ready = true makes its VPC origin and distribution.
################################################################################

locals {
  # AWS managed policies
  caching_disabled                  = "4135ea2d-6df8-44a3-9df3-4b5a84be39ad"
  all_viewer_except_host            = "b689b0a8-53d0-40ab-baf2-68738e2966ac"
  all_viewer_and_cloudfront_headers = "33f36d7e-f396-46d9-90e0-52428a34d9dc"
  # the website: the visitor's own headers and CloudFront's (CloudFront-Viewer-Address for the sign-up limit), but
  # not Host, which the public ALB would otherwise see as the cloudfront.net name
  admin_edge = var.enable_https_edge && var.admin_alb_ready
}

data "aws_ec2_managed_prefix_list" "cloudfront" {
  count = var.enable_https_edge ? 1 : 0
  name  = "com.amazonaws.global.cloudfront.origin-facing"
}

resource "aws_security_group" "admin_alb" {
  count = var.enable_https_edge ? 1 : 0

  name        = "${local.name}-admin-alb"
  description = "Admin page internal ALB: CloudFront only"
  vpc_id      = module.vpc.vpc_id

  tags = {
    Name = "${local.name}-admin-alb"
  }
}

resource "aws_vpc_security_group_ingress_rule" "admin_alb_cloudfront" {
  count = var.enable_https_edge ? 1 : 0

  security_group_id = aws_security_group.admin_alb[0].id
  description       = "CloudFront VPC origin"
  ip_protocol       = "tcp"
  from_port         = 80
  to_port           = 80
  prefix_list_id    = data.aws_ec2_managed_prefix_list.cloudfront[0].id
}

resource "aws_vpc_security_group_egress_rule" "admin_alb" {
  count = var.enable_https_edge ? 1 : 0

  security_group_id = aws_security_group.admin_alb[0].id
  description       = "To the admin page pods"
  ip_protocol       = "-1"
  cidr_ipv4         = module.vpc.vpc_cidr_block
}

# ------------------------------------------------------------------ website

data "aws_lb" "web_edge" {
  count = var.enable_https_edge ? 1 : 0
  name  = "forever-web"
}

resource "aws_cloudfront_distribution" "web" {
  count = var.enable_https_edge ? 1 : 0

  enabled         = true
  comment         = "${local.name} website over HTTPS"
  price_class     = "PriceClass_100"
  is_ipv6_enabled = true

  origin {
    origin_id   = "web"
    domain_name = data.aws_lb.web_edge[0].dns_name
    custom_origin_config {
      http_port              = 80
      https_port             = 443
      origin_protocol_policy = "http-only"
      origin_ssl_protocols   = ["TLSv1.2"]
    }
    # the website's ALB is also public, so it believes x-forever-viewer only beside this secret (ForeverLauncher #54)
    dynamic "custom_header" {
      for_each = var.web_origin_secret == "" ? [] : [var.web_origin_secret]
      content {
        name  = "x-forever-origin"
        value = custom_header.value
      }
    }
  }

  default_cache_behavior {
    target_origin_id         = "web"
    viewer_protocol_policy   = "redirect-to-https"
    allowed_methods          = ["GET", "HEAD", "OPTIONS", "PUT", "POST", "PATCH", "DELETE"]
    cached_methods           = ["GET", "HEAD"]
    compress                 = true
    cache_policy_id          = local.caching_disabled
    origin_request_policy_id = aws_cloudfront_origin_request_policy.web[0].id

    # the visitor's address as a viewer header, which the policy forwards (it leaves out CloudFront's own headers)
    function_association {
      event_type   = "viewer-request"
      function_arn = aws_cloudfront_function.web_viewer[0].arn
    }
  }

  restrictions {
    geo_restriction {
      restriction_type = "none"
    }
  }

  viewer_certificate {
    cloudfront_default_certificate = true
  }
}

resource "aws_cloudfront_function" "web_viewer" {
  count = var.enable_https_edge ? 1 : 0

  name    = "${local.name}-web-viewer"
  runtime = "cloudfront-js-2.0"
  comment = "Names the website's visitor in x-forever-viewer, for the sign-up limit"
  publish = true
  code    = file("${path.module}/web-viewer.js")
}

resource "aws_cloudfront_origin_request_policy" "web" {
  count = var.enable_https_edge ? 1 : 0

  name    = "${local.name}-web"
  comment = "Everything the visitor sent but Host, and the visitor's address"
  cookies_config {
    cookie_behavior = "all"
  }
  query_strings_config {
    query_string_behavior = "all"
  }
  headers_config {
    header_behavior = "allExcept"
    headers {
      items = ["Host"]
    }
  }
}

# ------------------------------------------------------------------ admin page

data "aws_lb" "admin" {
  count = local.admin_edge ? 1 : 0
  name  = "forever-admin"
}

resource "aws_cloudfront_vpc_origin" "admin" {
  count = local.admin_edge ? 1 : 0

  vpc_origin_endpoint_config {
    name                   = "${local.name}-admin"
    arn                    = data.aws_lb.admin[0].arn
    http_port              = 80
    https_port             = 443
    origin_protocol_policy = "http-only"

    origin_ssl_protocols {
      items    = ["TLSv1.2"]
      quantity = 1
    }
  }
}

resource "aws_cloudfront_function" "admin_allow" {
  count = local.admin_edge && length(var.admin_allowed_cidrs) > 0 ? 1 : 0

  name    = "${local.name}-admin-allow"
  runtime = "cloudfront-js-2.0"
  comment = "The admin page answers only admin_allowed_cidrs"
  publish = true
  code = templatefile("${path.module}/admin-allow.js", {
    cidrs = jsonencode([for c in var.admin_allowed_cidrs : [split("/", c)[0], tonumber(split("/", c)[1])]])
  })
}

resource "aws_cloudfront_distribution" "admin" {
  count = local.admin_edge ? 1 : 0

  enabled     = true
  comment     = "${local.name} admin page over HTTPS"
  price_class = "PriceClass_100"
  # IPv4 only, so admin_allowed_cidrs (IPv4) covers every visitor
  is_ipv6_enabled = false

  origin {
    origin_id   = "admin"
    domain_name = data.aws_lb.admin[0].dns_name
    vpc_origin_config {
      vpc_origin_id = aws_cloudfront_vpc_origin.admin[0].id
    }
  }

  default_cache_behavior {
    target_origin_id       = "admin"
    viewer_protocol_policy = "redirect-to-https"
    allowed_methods        = ["GET", "HEAD", "OPTIONS", "PUT", "POST", "PATCH", "DELETE"]
    cached_methods         = ["GET", "HEAD"]
    compress               = true
    cache_policy_id        = local.caching_disabled
    # CloudFront-Viewer-Address (sign-in limits per visitor) and CloudFront-Forwarded-Proto (Secure cookies)
    origin_request_policy_id = local.all_viewer_and_cloudfront_headers

    dynamic "function_association" {
      for_each = aws_cloudfront_function.admin_allow
      content {
        event_type   = "viewer-request"
        function_arn = function_association.value.arn
      }
    }
  }

  restrictions {
    geo_restriction {
      restriction_type = "none"
    }
  }

  viewer_certificate {
    cloudfront_default_certificate = true
  }
}
