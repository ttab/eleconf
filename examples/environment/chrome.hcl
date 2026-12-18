# The environment's blocks: what every installation following this branch
# has in common. A deployment of elephant-environment is one environment,
# and this is its content; stage follows one branch and production another.
# In a real configuration repository these blocks sit in the same directory
# as the repository's document, schema_set and metric blocks.
#
# What differs between installations is not here: service addresses and the
# observability collector are the newsroom client's deployment
# configuration, and the label is elephant-environment's
# --environment-label.
#
# Plugin ids, versions, settings, units and flags here are PLACEHOLDER
# values, not TT's.

environment {
  name     = "TT"
  language = "sv-se"
}

core {
  version = "v1.4.0" # PLACEHOLDER
}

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

host {
  ui_configuration = {
    theme = "tt"
  }
}
