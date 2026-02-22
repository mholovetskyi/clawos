{ config, lib, pkgs, ... }:

let
  cfg = config.services.clawos-skill-manager;
in {
  options.services.clawos-skill-manager = {
    enable = lib.mkEnableOption "ClawOS skill manager";

    skillRegistry = lib.mkOption {
      type    = lib.types.path;
      default = "/var/lib/clawos/skills";
      description = "Directory where skill manifests are symlinked.";
    };

    installedSkills = lib.mkOption {
      type    = lib.types.listOf lib.types.package;
      default = [];
      description = "List of skill packages to install and register.";
      example = lib.literalExpression "[ pkgs.clawos-skill-web-search ]";
    };

    enableAppArmor = lib.mkOption {
      type    = lib.types.bool;
      default = true;
      description = "Whether to load AppArmor profiles from installed skills.";
    };
  };

  config = lib.mkIf cfg.enable {
    # Enable AppArmor if requested
    security.apparmor.enable = lib.mkIf cfg.enableAppArmor true;

    # Load AppArmor profiles from each installed skill package.
    security.apparmor.policies = lib.mkIf cfg.enableAppArmor (
      lib.listToAttrs (lib.concatMap (pkg:
        let profileDir = "${pkg}/share/apparmor.d";
        in lib.optional (builtins.pathExists profileDir)
          (lib.nameValuePair pkg.pname {
            enable = true;
            enforce = true;
            profile = builtins.readFile (lib.head (lib.filesystem.listFilesRecursive profileDir));
          })
      ) cfg.installedSkills)
    );

    # Create skill registry directory and symlink manifests.
    systemd.tmpfiles.rules = [
      "d ${cfg.skillRegistry} 0755 root root -"
    ] ++ lib.concatMap (pkg:
      let skillsDir = "${pkg}/share/clawos/skills";
      in lib.optionals (builtins.pathExists skillsDir)
        (map (skillName:
          "L ${cfg.skillRegistry}/${skillName} - - - - ${skillsDir}/${skillName}"
        ) (builtins.attrNames (builtins.readDir skillsDir)))
    ) cfg.installedSkills;
  };
}
