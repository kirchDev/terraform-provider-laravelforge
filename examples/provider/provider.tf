terraform {
  required_providers {
    laravelforge = {
      source = "kirchdev/laravelforge"
    }
  }
}

# Set FORGE_TOKEN in the environment. Pin a compatible release in production.
provider "laravelforge" {}
