resource "laravelforge_org_server_credential_vpc" "example" {
  organization = "example"
  credential   = 5
  name         = "app"
  region       = "eu-west-1"
}
