package main

import "strings"

// Use exact OpenAPI operation IDs. A new endpoint, even in a known group,
// must receive a deliberate Terraform mapping or an explicit exclusion.
type binding struct {
	resources, sources []string
	note               string
}

func bindings() map[string]binding {
	const org = "organizations."
	const server = org + "servers."
	const site = server + "sites."
	const createDelete = "store destroy"
	const writes = "store update destroy"
	result := map[string]binding{}
	register := func(id, resources, sources, note string) {
		if _, ok := result[id]; ok {
			panic("duplicate Forge operation mapping for " + id)
		}
		result[id] = binding{strings.Fields(resources), strings.Fields(sources), note}
	}
	manage := func(family, actions, resources string) {
		for _, action := range strings.Fields(actions) {
			register(family+"."+action, resources, "", "")
		}
	}
	read := func(id, resources, src string) { register(id, resources, src, "") }
	detail := func(family, name, actions string) {
		read(family+".show", name, name)
		manage(family, actions, name)
	}
	action := func(id, note string) { register(id, "", "", note) }

	read("user.show", "", "current_user")
	register("me", "", "current_user", "Equivalent alias. The provider reads /user.")
	read("organizations.show", "", "organization")
	read("providers.show", "", "provider")
	read("providers.regions.show", "", "provider_region region")
	read("providers.sizes.show", "", "provider_size")
	read("providers.regions.sizes.show", "", "provider_region_size")
	read("permissions.show", "", "permission")
	read("predefined-roles.show", "", "predefined_role")

	read(org+"server-credentials.index", "", "org_server_credential_lookup")
	read(org+"server-credentials.show", "", "org_server_credential credential")
	detail(org+"server-credentials.vpcs", "org_server_credential_vpc", "store")
	detail(org+"storage-providers", "org_storage_provider", writes)
	detail(org+"roles", "org_role", writes)
	read(org+"roles.permissions.index", "org_role", "org_role_permission")
	detail(org+"teams", "team", writes)
	read(org+"teams.members.index", "team org_team_member", "team")
	detail(org+"teams.members", "org_team_member", "update destroy")
	read(org+"teams.invites.index", "org_team_invite", "")
	detail(org+"teams.invites", "org_team_invite", createDelete)
	for _, share := range []struct{ path, name, alias string }{
		{"recipes", "org_team_recipe_share", ""},
		{"servers", "org_team_server_share", ""},
		{"server-credentials", "org_team_server_credential_share", " org_server_credential"},
	} {
		family := org + "teams." + share.path
		read(family+".index", share.name+share.alias, share.name)
		manage(family, createDelete, share.name+share.alias)
	}
	// The published store ID uses the singular "organization".
	manage("organization.recipes", "store", "recipe")
	detail(org+"recipes", "recipe", "update destroy")
	read(org+"recipes.runs.show", "", "org_recipe_run")
	read("forge-recipes.show", "", "forge_recipe")
	action(org+"recipes.runs.store", "Executes a recipe on selected servers.")
	action("forge-recipes.runs.store", "Executes a built-in recipe.")

	detail(org+"servers", "server", writes)
	read(server+"archives.index", "server_archive", "server_archive")
	manage(server+"archives", createDelete, "server_archive")
	detail(server+"ssh-keys", "server_ssh_key", createDelete)
	read(server+"ssh-keys.index", "server_ssh_key", "")
	read(server+"key.show", "", "server_key")
	action(server+"key.update", "Rotates the server SSH key pair.")
	read(server+"events.show", "", "server_event")
	read(server+"events.output.show", "", "server_event_output")
	action(server+"actions.store", "Reboots or power cycles the server.")
	for _, service := range []string{"nginx", "postgres", "redis", "mysql", "php", "supervisor"} {
		action(server+"services."+service+".actions.store", "Executes a service operation without a matching state endpoint.")
	}
	read(server+"logs.show", "", "server_log")
	action(server+"logs.destroy", "Clears an existing log.")
	read(server+"network.show", "server_network", "server_network server_network_info")
	manage(server+"network", "update", "server_network")
	detail(server+"firewall-rules", "firewall_rule", createDelete)
	read(server+"firewall-rules.index", "firewall_rule", "")
	detail(server+"monitors", "monitor", createDelete)
	detail(server+"nginx.templates", "nginx_template", writes)
	detail(server+"database.schemas", "database", createDelete)
	action(server+"database.schemas.synchronizations.store", "Synchronizes the database inventory on demand.")
	detail(server+"database.users", "database_user", writes)
	manage(server+"database.password", "update", "database_password")
	detail(server+"database.backups", "server_backup_configuration", writes)
	read(server+"database.backups.index", "server_backup_configuration", "")
	read(server+"database.backups.instances.show", "", "server_backup_instance")
	action(server+"database.backups.instances.store", "Creates a manual backup. Use a backup configuration for a schedule.")
	action(server+"database.backups.instances.destroy", "Deletes one backup from the recorded history.")
	action(server+"database.backups.instances.restores.store", "Restores a backup over a database.")

	const processes = "server_background_process daemon worker"
	read(server+"background-processes.show", processes, processes)
	manage(server+"background-processes", writes, processes)
	register(server+"background-processes.actions.store", processes, "", "Only start and stop express the configured running state. Restart and empty-log are one-off actions.")
	read(server+"background-processes.log.show", "", "server_background_process_log")
	detail(server+"scheduled-jobs", "scheduled_job", createDelete)
	read(server+"scheduled-jobs.outputs.show", "", "scheduled_job_output")
	detail(site+"scheduled-jobs", "site_scheduled_job", createDelete)
	read(site+"scheduled-jobs.outputs.show", "", "site_scheduled_job_output")
	for _, name := range []string{"cli", "site"} {
		family := server + "php." + name + "-version"
		entity := "server_php_" + name + "_version"
		read(family+".show", entity+" server_php_version", entity)
		manage(family, "update", entity+" server_php_version")
	}
	detail(server+"php.versions", "server_php_version", createDelete)
	read(server+"php.versions.index", "server_php_version server_php_fpm_config", "")
	action(server+"php.versions.update", "Installs the latest patch on demand. No target patch can be selected.")
	for _, name := range []string{"cli", "fpm", "pool"} {
		detail(server+"php.versions.configs."+name, "server_php_"+name+"_config", "update")
	}
	const settings = "server_php_max_execution_time server_php_max_upload_size"
	for _, setting := range []string{"max-execution-time", "max-upload-size"} {
		family := server + "php." + setting
		read(family+".show", settings, "server_php_"+strings.ReplaceAll(setting, "-", "_"))
		manage(family, "update", settings)
	}
	read(server+"php.opcache.show", "server_php_opcache "+settings, "server_php_opcache")
	manage(server+"php.opcache", createDelete, "server_php_opcache")

	read(org+"sites.show", "site load_balancer_site site_git site_push_to_deploy", "site org_site_lookup")
	read(server+"sites.index", "site load_balancer_site site_git site_push_to_deploy", "")
	manage(server+"sites", "store update", "site")
	manage(server+"sites", "storeOnBalancer", "load_balancer_site")
	manage(server+"sites", "destroy", "site load_balancer_site")
	manage(site+"git", "update", "site_git")
	detail(site+"healthcheck", "site_healthcheck", "update")
	detail(site+"environment", "site_environment", "update")
	detail(site+"nginx", "site_nginx", "update")
	detail(site+"composer.credentials", "site_composer_credential", writes)
	detail(site+"npm.credentials", "site_npm_credential", writes)
	read(site+"load-balancing-nodes.index", "site_load_balancing load_balancer_site", "site_load_balancing")
	manage(site+"load-balancing-nodes", "update", "site_load_balancing load_balancer_site")
	detail(site+"heartbeats", "site_heartbeat", writes)
	detail(site+"security-rules", "security_rule", writes)
	detail(site+"webhooks", "webhook", createDelete)
	read(site+"webhooks.index", "webhook", "")
	detail(site+"redirect-rules", "redirect_rule", createDelete)
	read(site+"redirect-rules.index", "redirect_rule redirect_rule_order", "")
	read(site+"redirect-rules.export", "redirect_rule_order", "redirect_rules_export")
	manage(site+"redirect-rules", "reorder", "redirect_rule_order")
	action(site+"redirect-rules.import", "Bulk CSV import can append or overwrite rules. Manage individual redirects and their order instead.")
	detail(site+"domains", "site_domain", writes)
	manage(site+"domains.actions", "store", "site_domain")
	read(site+"domains.configurations", "", "site_domain_configuration")
	detail(site+"domains.nginx", "site_domain_nginx", "update")
	detail(site+"domains.certificates", "ssl_certificate", createDelete)
	read(site+"domains.certificates.active", "", "ssl_certificate")
	register(site+"domains.certificate.show", "", "ssl_certificate", "Fallback for active certificate lookup.")
	manage(site+"domains.certificates.actions", "store", "ssl_certificate")
	for _, name := range []string{"horizon", "octane", "reverb", "pulse", "laravel-maintenance", "laravel-scheduler"} {
		detail(site+"integrations."+name, "site_"+strings.ReplaceAll(name, "-", "_"), createDelete)
	}
	detail(site+"integrations.inertia", "site_inertia", "store")
	for _, name := range []string{"application", "nginx-access", "nginx-error"} {
		read(site+"logs."+name+".show", "", "site_"+strings.ReplaceAll(name, "-", "_")+"_log")
		action(site+"logs."+name+".destroy", "Clears an existing log.")
	}
	read(site+"commands.show", "", "site_command")
	read(site+"commands.output.show", "", "site_command_output")
	action(site+"commands.store", "Executes a command on the remote site.")
	action(site+"commands.destroy", "Removes an entry from command history.")
	read(site+"deployments.show", "", "site_deployment")
	read(site+"deployments.log.show", "", "site_deployment_log")
	read(site+"deployments.status.show", "", "site_deployment_status")
	action(site+"deployments.store", "Triggers an immediate deployment.")
	action(site+"deployments.status.destroy", "Resets deployment status on demand.")
	detail(site+"deployments.script", "site_deploy_script", "update")
	detail(site+"deployments.deploy-hook", "site_deploy_hook", "update")
	manage(site+"deployments.push-to-deploy", createDelete, "site_push_to_deploy")
	detail(site+"deploy-key", "site_deploy_key", createDelete)

	for id, names := range collectionNames {
		entry := result[id]
		entry.sources = append(entry.sources, names[0])
		result[id] = entry
	}
	return result
}
