# The environments' shared blocks: every environment the configuration
# directory has a "<environment id>.env.hcl" file for gets these. In a real
# configuration repository they sit in the same directory as the
# repository's document, schema_set and metric blocks.
#
# Plugin ids, versions, settings, units and flags here are PLACEHOLDER
# values, not TT's.

# A hub plugin, with its settings as an HCL object.
plugin "se.tt.print" {
  version = "v2.3.1" # PLACEHOLDER

  settings = {
    default_layout = "broadsheet"
  }
}

# A built-in plugin: no version, settings only.
plugin "core.editor" {
  settings = {
    spellcheck = true
  }
}

flags = {
  "new-planning" = true # PLACEHOLDER
}

unit "core://unit/sport" { # PLACEHOLDER
  plugin "se.tt.results" {
    version = "v1.2.0" # PLACEHOLDER
  }

  flags = {
    "live-scores" = true
  }

  preferred_handlers = {
    "core/article" = "se.tt.print"
  }
}
