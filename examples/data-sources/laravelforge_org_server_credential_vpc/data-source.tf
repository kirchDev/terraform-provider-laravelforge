data "laravelforge_org_server_credential_vpc" "example" {
  organization = "example"
  credential   = 5
  region       = "eu-west-1"
  id           = "vpc-example"
}
