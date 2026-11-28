output "bucket_name" {
  description = "Bucket name for the development environment's local backend settings."
  value       = aws_s3_bucket.state.bucket
}

output "bucket_region" {
  description = "Region for the state backend."
  value       = "us-east-1"
}
