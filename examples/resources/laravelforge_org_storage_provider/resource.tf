# This S3 example requires an EC2 instance role with bucket access.
resource "laravelforge_org_storage_provider" "example" {
  organization   = "example"
  name           = "Archive"
  cloud_provider = "s3"
  bucket         = "example-forge-backups"
  region         = "eu-west-1"
  assume_role    = true
}
