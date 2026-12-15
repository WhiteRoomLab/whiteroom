# The release of whiteroom (docs 9.4): static executables, and the archive of them with the license and the notices.
# flake.nix makes the four packages of it for x86_64-linux and aarch64-linux; a build of one system is on that system:
#
#	nix build .#release         whiteroom-VERSION-linux-ARCH.tar.gz
#	nix build .#release-smoke   runs the executables of the archive: init, serve, version, stop, check
#
# whiteroom-db is linked statically with musl and the core (the build of the daemon in the dev shell links glibc
# dynamically, and its interpreter is in /nix/store). whiteroom is built without cgo.
{
  pkgs,
  go,
  # The tools of the core: coreToolsOf in flake.nix.
  coreTools,
  # go.mod, cmd and internal.
  src,
  # The line of release/VERSION.
  version,
  # The commit of the flake, or dirtyRev.
  rev,
  # The modification time of the files of the archive, in seconds.
  lastModified,
}:
let
  inherit (pkgs) lib;

  arch = if pkgs.stdenv.hostPlatform.isAarch64 then "arm64" else "amd64";
  name = "whiteroom-${version}-linux-${arch}";

  musl = pkgs.pkgsMusl;
  muslCC = "${musl.stdenv.cc.out}/bin/cc";
  gcc = musl.stdenv.cc.cc;

  versionFlags = "-X main.version=${version} -X main.commit=${rev}";

  versionLine = {
    whiteroom = "whiteroom ${version} (commit ${rev})";
    whiteroom-db = "whiteroom-db ${version} (commit ${rev}; engine: core)";
  };

  whiteroom-db = pkgs.stdenv.mkDerivation {
    pname = "whiteroom-db";
    inherit version src;
    nativeBuildInputs = [
      go
      coreTools.gprbuild
    ];
    env = {
      CGO_ENABLED = "1";
      GOTOOLCHAIN = "local";
      GOPROXY = "off";
    };
    dontConfigure = true;
    dontFixup = true;
    # The core is built with the GNAT of nix and the gcc of stdenv, as in the dev shell (GNAT goes last in PATH so that
    # build.sh keeps the gcc of stdenv); only the link takes the cc of musl.
    buildPhase = ''
      runHook preBuild
      export HOME=$TMPDIR
      export PATH="$PATH:${coreTools.gnatBin}"
      sh internal/logdb/core/build.sh
      CC=${muslCC} go build -trimpath -tags 'whiteroom_core osusergo netgo' \
        -ldflags '-linkmode external -extldflags "-static -Wl,-z,stack-size=8388608" ${versionFlags}' \
        -o whiteroom-db ./cmd/whiteroom-db
      readelf -lW whiteroom-db >ph
      readelf -d whiteroom-db >dyn 2>&1 || true
      if grep -q INTERP ph || ! grep -q "There is no dynamic section" dyn; then
        echo "whiteroom-db is not static" >&2
        exit 1
      fi
      # musl takes the stack of its threads from the memsz of PT_GNU_STACK (its default is 128 KiB): 8 MiB, as in glibc.
      awk '$1 == "GNU_STACK" && $6 == "0x800000" { ok = 1 } END { exit !ok }' ph || {
        echo "the stack of whiteroom-db is not 8 MiB" >&2
        exit 1
      }
      test "$(./whiteroom-db help | head -n 1)" = "engine: core"
      test "$(./whiteroom-db version)" = ${lib.escapeShellArg versionLine.whiteroom-db}
      runHook postBuild
    '';
    installPhase = ''
      runHook preInstall
      install -D whiteroom-db $out/bin/whiteroom-db
      runHook postInstall
    '';
  };

  whiteroom = pkgs.stdenv.mkDerivation {
    pname = "whiteroom";
    inherit version src;
    nativeBuildInputs = [ go ];
    env = {
      CGO_ENABLED = "0";
      GOTOOLCHAIN = "local";
      GOPROXY = "off";
    };
    dontConfigure = true;
    dontFixup = true;
    buildPhase = ''
      runHook preBuild
      export HOME=$TMPDIR
      go build -trimpath -ldflags '${versionFlags}' -o whiteroom ./cmd/whiteroom
      readelf -lW whiteroom >ph
      readelf -d whiteroom >dyn 2>&1 || true
      if grep -q INTERP ph || ! grep -q "There is no dynamic section" dyn; then
        echo "whiteroom is not static" >&2
        exit 1
      fi
      test "$(./whiteroom version)" = ${lib.escapeShellArg versionLine.whiteroom}
      runHook postBuild
    '';
    installPhase = ''
      runHook preInstall
      install -D whiteroom $out/bin/whiteroom
      runHook postInstall
    '';
  };

  # What of the executables comes from other works, with the line of the notices that has its license. The texts are
  # taken from the sources that the build uses, and from this repository; sentinel is a phrase that the text must have.
  sections = [
    {
      title = "Go ${go.version}";
      sentinel = "Redistribution and use in source and binary forms";
      text = "tar -xzOf ${go.src} go/LICENSE";
    }
    {
      title = "Unicode Character Database";
      sentinel = "UNICODE LICENSE V3";
      text = "cat ${../internal/nfc/UNICODE-LICENSE.txt}";
    }
    {
      title = "WHATWG HTML Standard";
      sentinel = "Creative Commons Attribution 4.0";
      text = "cat ${../internal/html/WHATWG-LICENSE.txt}";
    }
    {
      title = "musl ${musl.musl.version}";
      sentinel = "MIT license";
      text = "tar -xzOf ${musl.musl.src} musl-${musl.musl.version}/COPYRIGHT";
    }
    {
      title = "GCC Runtime Library Exception";
      sentinel = "GCC RUNTIME LIBRARY EXCEPTION";
      text = "tar -xJO --occurrence=1 -f ${gcc.src} gcc-${gcc.version}/COPYING.RUNTIME";
    }
  ];

  notices =
    pkgs.runCommand "whiteroom-notices"
      {
        nativeBuildInputs = [ pkgs.xz ];
      }
      ''
        sed -e 's/@VERSION@/${version}/' -e 's/@GO_VERSION@/${go.version}/' \
          -e 's/@MUSL_VERSION@/${musl.musl.version}/' -e 's/@GCC_VERSION@/${gcc.version}/' \
          ${./THIRD_PARTY_NOTICES.in} >notices
        # The text of each section is not empty and has its sentinel before it is added, and the heading is in the notices.
        ${lib.concatMapStrings (s: ''
          ${s.text} >section
          test -s section || { echo ${lib.escapeShellArg "the text of ${s.title} is empty"} >&2; exit 1; }
          grep -qF ${lib.escapeShellArg s.sentinel} section || {
            echo ${lib.escapeShellArg "the text of ${s.title} has not its sentinel"} >&2
            exit 1
          }
          {
            echo
            echo ================================================================================
            echo ${lib.escapeShellArg s.title}
            echo ================================================================================
            echo
            cat section
          } >>notices
          grep -qxF ${lib.escapeShellArg s.title} notices
        '') sections}
        grep -q "@[A-Z_]\+@" notices && { echo "a placeholder is left in the notices" >&2; exit 1; }
        install -D notices $out/THIRD_PARTY_NOTICES
      '';

  # Names in the archive, in the order of tar --sort=name.
  members = [
    "${name}/"
    "${name}/LICENSE"
    "${name}/THIRD_PARTY_NOTICES"
    "${name}/whiteroom"
    "${name}/whiteroom-db"
  ];

  # The headings of the sections that the notices must have (lines of grep patterns).
  requiredNotices = [
    "^Go [0-9]"
    "^Unicode Character Database$"
    "^WHATWG HTML Standard$"
    "^musl [0-9]"
    "^GCC Runtime Library Exception$"
  ];

  release =
    pkgs.runCommand "${name}-archive"
      {
        nativeBuildInputs = [
          pkgs.gnutar
          pkgs.gzip
        ];
      }
      ''
        mkdir -p root/${name}
        cp ${../LICENSE} root/${name}/LICENSE
        cp ${notices}/THIRD_PARTY_NOTICES root/${name}/THIRD_PARTY_NOTICES
        cp ${whiteroom}/bin/whiteroom ${whiteroom-db}/bin/whiteroom-db root/${name}/
        chmod 0644 root/${name}/LICENSE root/${name}/THIRD_PARTY_NOTICES
        chmod 0755 root/${name}/whiteroom root/${name}/whiteroom-db root/${name} root
        mkdir $out
        tar -C root --sort=name --mtime=@${toString lastModified} --owner=0 --group=0 --numeric-owner --format=gnu \
          -cf - ${name} | gzip -n -9 >$out/${name}.tar.gz
        # The archive has what it should, and no more.
        tar -tzf $out/${name}.tar.gz >list
        printf '%s\n' ${lib.escapeShellArgs members} | diff -u - list
        # The notices of the archive have a section for each work that the executables contain. This list is not made from
        # sections: a section that is dropped from there must fail here.
        tar -xzOf $out/${name}.tar.gz ${name}/THIRD_PARTY_NOTICES >notices
        ${lib.concatMapStrings (h: ''
          grep -q ${lib.escapeShellArg h} notices
        '') requiredNotices}
      '';

  release-smoke =
    pkgs.runCommand "whiteroom-release-smoke-${version}"
      {
        nativeBuildInputs = [
          pkgs.gnutar
          pkgs.gzip
        ];
      }
      ''
        work=$TMPDIR/smoke
        mkdir $work
        cd $work
        tar -xzf ${release}/${name}.tar.gz
        bin=$work/${name}

        # The socket directory is short and private: the path of a socket is 107 bytes at most.
        mkdir -m 0700 run tmp
        cp -r ${src}/internal/build/testdata/site site
        chmod -R u+w site
        cat >config.yaml <<EOF
        data: $work/data
        db: $work/run
        site: $work/site
        theme: ${src}/internal/theme/testdata/example
        out: $work/out
        cache: $work/cache
        tmp: $work/tmp
        EOF
        export TMPDIR=$work/tmp

        # Each command that waits has a limit, and the output of the daemon is on the standard error if the test fails.
        t="timeout 120"
        $t $bin/whiteroom-db init -config config.yaml
        $bin/whiteroom-db serve -config config.yaml >serve.out 2>serve.err &
        daemon=$!
        trap 'kill $daemon 2>/dev/null || true; for f in serve.err serve.out; do echo "== $f" >&2; cat $f >&2; done' EXIT
        for _ in $(seq 100); do
          [ -s serve.out ] && break
          kill -0 $daemon
          sleep 0.1
        done
        head -n 1 serve.out
        head -n 1 serve.out | grep -q '; engine: core)$'

        # The password is the first line of the standard input.
        echo 'violet kettle harbour lantern' |
          $t $bin/whiteroom init -config config.yaml -login admin -name 'Site Admin' -email admin@example.com $work/site

        test "$($bin/whiteroom version)" = ${lib.escapeShellArg versionLine.whiteroom}
        test "$($bin/whiteroom-db version)" = ${lib.escapeShellArg versionLine.whiteroom-db}

        # wait is a builtin, which timeout cannot run: a watchdog kills a daemon that does not stop.
        kill -TERM $daemon
        { sleep 120; kill -KILL $daemon 2>/dev/null; } &
        watchdog=$!
        wait $daemon
        kill $watchdog 2>/dev/null || true
        trap - EXIT
        $t $bin/whiteroom-db check -data $work/data

        mkdir $out
        cp serve.out $out/
      '';
in
# requiredNotices is not made from sections, so a section added to one only is caught here.
assert lib.assertMsg (
  lib.length sections == lib.length requiredNotices
) "sections and requiredNotices of release/release.nix have not the same number of entries";
{
  inherit
    whiteroom-db
    whiteroom
    release
    release-smoke
    ;
}
