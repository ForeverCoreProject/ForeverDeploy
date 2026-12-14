################################################################################
# Launcher downloads (optional, enable_launcher_downloads): a private bucket served only through CloudFront (origin
# access control), so the files get public HTTPS links on the distribution's own *.cloudfront.net name without a
# public bucket or a domain. The website points LAUNCHER_LINUX_URL / _WINDOWS_URL / _MAC_URL at
# https://<launcher_downloads_domain>/launchers/<file>; upload with `aws s3 cp <file> s3://<bucket>/launchers/`.
################################################################################

resource "aws_s3_bucket" "downloads" {
  count = var.enable_launcher_downloads ? 1 : 0

  bucket_prefix = "${local.name}-downloads-"
  force_destroy = var.allow_destroy_with_data
}

resource "aws_s3_bucket_public_access_block" "downloads" {
  count = var.enable_launcher_downloads && var.manage_bucket_public_access_block ? 1 : 0

  bucket = aws_s3_bucket.downloads[0].id

  block_public_acls       = true
  block_public_policy     = true
  ignore_public_acls      = true
  restrict_public_buckets = true
}

resource "aws_s3_bucket_ownership_controls" "downloads" {
  count = var.enable_launcher_downloads ? 1 : 0

  bucket = aws_s3_bucket.downloads[0].id

  rule {
    object_ownership = "BucketOwnerEnforced"
  }
}

resource "aws_s3_bucket_server_side_encryption_configuration" "downloads" {
  count = var.enable_launcher_downloads ? 1 : 0

  bucket = aws_s3_bucket.downloads[0].id

  rule {
    apply_server_side_encryption_by_default {
      sse_algorithm = "AES256"
    }
    bucket_key_enabled = true
  }
}

resource "aws_cloudfront_origin_access_control" "downloads" {
  count = var.enable_launcher_downloads ? 1 : 0

  name                              = "${local.name}-downloads"
  description                       = "CloudFront reads the launcher downloads bucket"
  origin_access_control_origin_type = "s3"
  signing_behavior                  = "always"
  signing_protocol                  = "sigv4"
}

resource "aws_cloudfront_distribution" "downloads" {
  count = var.enable_launcher_downloads ? 1 : 0

  enabled         = true
  comment         = "${local.name} launcher downloads"
  price_class     = "PriceClass_100"
  is_ipv6_enabled = true

  origin {
    origin_id                = "downloads"
    domain_name              = aws_s3_bucket.downloads[0].bucket_regional_domain_name
    origin_access_control_id = aws_cloudfront_origin_access_control.downloads[0].id
  }

  default_cache_behavior {
    target_origin_id       = "downloads"
    viewer_protocol_policy = "redirect-to-https"
    allowed_methods        = ["GET", "HEAD"]
    cached_methods         = ["GET", "HEAD"]
    compress               = false
    # Managed-CachingOptimized
    cache_policy_id = "658327ea-f89d-4fab-a63d-7e88639e58f6"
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

data "aws_iam_policy_document" "downloads_bucket" {
  count = var.enable_launcher_downloads ? 1 : 0

  statement {
    sid       = "CloudFrontReadOnly"
    actions   = ["s3:GetObject"]
    resources = ["${aws_s3_bucket.downloads[0].arn}/launchers/*"]

    principals {
      type        = "Service"
      identifiers = ["cloudfront.amazonaws.com"]
    }

    condition {
      test     = "StringEquals"
      variable = "AWS:SourceArn"
      values   = [aws_cloudfront_distribution.downloads[0].arn]
    }
  }

  statement {
    sid       = "DenyInsecureTransport"
    effect    = "Deny"
    actions   = ["s3:*"]
    resources = [aws_s3_bucket.downloads[0].arn, "${aws_s3_bucket.downloads[0].arn}/*"]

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

resource "aws_s3_bucket_policy" "downloads" {
  count = var.enable_launcher_downloads ? 1 : 0

  bucket = aws_s3_bucket.downloads[0].id
  policy = data.aws_iam_policy_document.downloads_bucket[0].json

  depends_on = [aws_s3_bucket_public_access_block.downloads]
}
