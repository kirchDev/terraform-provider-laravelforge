resource "laravelforge_recipe" "example" {
  organization = "example"
  name         = "Check PHP"
  user         = "forge"
  script       = "php --version"
}
