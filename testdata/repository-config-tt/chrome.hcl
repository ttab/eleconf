# What every environment of this repository's installations has in common:
# the core module, the plugins with their versions and settings, the base
# flags and the unit targets. Every environment with a
# "<environment id>.env.hcl" file in this directory gets these blocks; a
# block or attribute set here may not be set again in such a file.
#
# The plugin ids, versions, settings, flags and unit subjects below are
# PLACEHOLDER values standing in for TT's real ones.

core {
  version = "v1.0.0" # PLACEHOLDER
}

# A plugin from the hub, with its settings as an HCL object.
plugin "se.tt.print" { # PLACEHOLDER
  version = "v1.0.0" # PLACEHOLDER

  settings = {
    default_layout = "broadsheet" # PLACEHOLDER
  }
}

# A built-in plugin: no version, settings only.
plugin "core.editor" { # PLACEHOLDER
  settings = {
    spellcheck = true # PLACEHOLDER
  }
}

flags = {
  "new-planning" = true # PLACEHOLDER
}

unit "core://unit/sport" { # PLACEHOLDER
  plugin "se.tt.results" { # PLACEHOLDER
    version = "v1.0.0" # PLACEHOLDER
  }

  flags = {
    "live-scores" = true # PLACEHOLDER
  }

  preferred_handlers = {
    "core/article" = "se.tt.print" # PLACEHOLDER
  }
}
