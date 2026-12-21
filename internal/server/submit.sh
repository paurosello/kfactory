#!/bin/sh
# kfactory submit helper: sends what was committed since the last accepted submit to the factory.
#
#   sh submit.sh "<title>" <description file>
#
# Run it inside the git workspace. Needs only sh, git, tar, base64 and curl or wget; POSIX sh (dash and
# busybox sh). It compares HEAD with refs/kfactory/submitted (the commit last accepted; the
# workspace's first commit when absent: the workspace is a depth-1 clone), builds a tar:
#
#   .kfactory-submit/title          one line
#   .kfactory-submit/description    Markdown
#   .kfactory-submit/deleted        paths, one per line
#   .kfactory-submit/base           "<blob sha>\t<path>" for every changed file that existed before
#   files/<path>                    the new content of every added or modified file
#
# posts it with Content-Type application/x-tar to "$KFACTORY_GATEWAY/author/change", prints the
# server's JSON answer, and moves refs/kfactory/submitted to the submitted HEAD only on HTTP 2xx. A
# 2xx answer with "changed": false (the branch already held this content) prints "nothing changed"
# instead of "accepted".
# It sends a placeholder Authorization header: the sandbox's egress replaces it with the caller's identity.
#
# On a 409 naming files someone else changed on the branch, it writes each text file's current
# branch content to conflicts/<path> next to this script (/data/conflicts/<path> when run as
# /data/submit.sh) and prints one line per file. It records, in <git dir>/kfactory-conflicts, the
# branch's blob of each file it was shown and the workspace's blob of it in the refused commit. A
# later run sends the branch's blob as the base of a path only once the committed file differs from
# the refused one (it was merged), so an unmerged file is refused again; for a file deleted on the
# branch, once HEAD has moved. A file whose content was not shown (binary or too large) is not
# recorded: it can only be left out of the change. The record and conflicts/ go on success.
#
# Refused here: uncommitted changes to tracked files, symlinks, submodules, file mode changes,
# new executable files, and paths git would have to quote (tab, newline, quote or backslash).
#
# Tested with /bin/sh and dash on macOS, with curl, and with busybox sh, tar and wget in a sandbox.

set -u

die() {
    printf 'submit: %s\n' "$*" >&2
    exit 1
}

[ $# -eq 2 ] || die 'usage: sh submit.sh "<title>" <description file>'
title=$1
desc_file=$2
[ -n "$title" ] || die "the title is empty"
case $title in
*'
'*) die "the title must be one line" ;;
esac
[ -f "$desc_file" ] && [ -r "$desc_file" ] || die "cannot read the description file: $desc_file"
[ -n "${KFACTORY_GATEWAY:-}" ] || die "KFACTORY_GATEWAY is not set"
url="${KFACTORY_GATEWAY%/}/author/change"
case $0 in
*/*) here=${0%/*} ;;
*) here=. ;;
esac
here=$(cd "$here" 2>/dev/null && pwd) || die "cannot find the directory of $0"
conflicts_dir="$here/conflicts"

top=$(git rev-parse --show-toplevel 2>/dev/null) || die "not inside a git workspace"
cd "$top" || die "cannot enter $top"
seen="$(git rev-parse --absolute-git-dir)/kfactory-conflicts" || die "cannot find the git directory"

head=$(git rev-parse --verify -q 'HEAD^{commit}') || die "the workspace has no commit"
if base=$(git rev-parse --verify -q 'refs/kfactory/submitted^{commit}'); then
    :
else
    # The workspace is a depth-1 clone: its first commit has no parent here.
    base=$(git rev-list --max-parents=0 HEAD | tail -n 1)
    [ -n "$base" ] || die "cannot find the workspace's first commit"
fi
[ "$base" != "$head" ] || die "nothing to submit: no commit since the last accepted submit"

git update-index -q --refresh >/dev/null 2>&1
git diff-index --quiet --cached HEAD -- && git diff-files --quiet -- ||
    die "there are uncommitted changes to tracked files; commit them (git add, git commit) first"

work=$(mktemp -d 2>/dev/null) || die "cannot create a temporary directory"
trap 'rm -rf "$work"' EXIT
trap 'exit 1' HUP INT TERM
stage="$work/stage"
mkdir -p "$stage/.kfactory-submit" "$stage/files" || die "cannot write to $work"
printf '%s\n' "$title" >"$stage/.kfactory-submit/title"
cat "$desc_file" >"$stage/.kfactory-submit/description" || die "cannot read $desc_file"
: >"$stage/.kfactory-submit/deleted"
: >"$stage/.kfactory-submit/base"

git -c core.quotePath=false diff --raw --no-renames --no-abbrev "$base" "$head" >"$work/diff" ||
    die "git diff failed"
[ -s "$work/diff" ] || die "nothing to submit: the commits since the last submit change no file"

tab=$(printf '\t')

# What a refused submit showed for a path: "<branch blob or absent>\t<the workspace's blob then, or
# none>", or nothing.
seen_of() {
    while IFS="$tab" read -r s a q; do
        if [ "$q" = "$1" ]; then
            printf '%s\t%s\n' "$s" "$a"
            return 0
        fi
    done <"$seen"
}
use_seen=0
if [ -f "$seen" ]; then
    if [ "$(sed -n '1s/^head //p' "$seen")" != "$head" ]; then
        use_seen=1
    else
        printf 'submit: nothing was committed since the last refused submit; merge the files in %s and commit first\n' \
            "$conflicts_dir" >&2
    fi
fi

count=0
while IFS= read -r line; do
    meta=${line%%"$tab"*}
    p=${line#*"$tab"}
    case $p in
    '"'*) die "a changed path holds a tab, newline, quote or backslash; rename it: $p" ;;
    esac
    # shellcheck disable=SC2086
    set -- $meta
    oldmode=${1#:}
    newmode=$2
    oldsha=$3
    newsha=$4
    st=$5
    for m in "$oldmode" "$newmode"; do
        case $m in
        120000) die "symlinks are not supported: $p" ;;
        160000) die "submodules are not supported: $p" ;;
        esac
    done
    case $st in
    A)
        [ "$newmode" = 100644 ] || die "file modes are not supported (new file with mode $newmode): $p"
        ;;
    M)
        [ "$oldmode" = "$newmode" ] || die "file mode changes are not supported: $p ($oldmode to $newmode)"
        ;;
    D) ;;
    *) die "unsupported change ($st): $p" ;;
    esac
    # The base the server checks: the blob this change started from, or the branch's blob a refused
    # submit showed, but only once the file differs from what was refused (it was merged since); a
    # file deleted on the branch counts as decided once HEAD has moved. A deletion keeps its own base
    # when the branch had deleted the file too: the server then drops it as already done.
    b=$oldsha
    [ "$st" = A ] && b=
    if [ -f "$seen" ]; then
        s=$(seen_of "$p")
        a=${s#*"$tab"}
        s=${s%%"$tab"*}
        now=$newsha
        [ "$st" = D ] && now=none
        case $s in
        '') ;;
        absent) [ "$use_seen" = 1 ] && [ "$st" != D ] && b= ;;
        *) [ "$now" != "$a" ] && b=$s ;;
        esac
    fi
    if [ -n "$b" ]; then
        printf '%s\t%s\n' "$b" "$p" >>"$stage/.kfactory-submit/base"
    fi
    if [ "$st" = D ]; then
        printf '%s\n' "$p" >>"$stage/.kfactory-submit/deleted"
    else
        case $p in
        */*) mkdir -p "$stage/files/${p%/*}" || die "cannot stage $p" ;;
        esac
        git cat-file blob "$newsha" >"$stage/files/$p" || die "cannot read $p from git"
    fi
    count=$((count + 1))
done <"$work/diff"

# COPYFILE_DISABLE keeps macOS tar from adding ._ files; other tars ignore it.
(cd "$stage" && COPYFILE_DISABLE=1 tar -cf "$work/change.tar" .kfactory-submit files) || die "tar failed"

# The tar goes as base64 text: busybox wget cuts a posted file at its first zero byte.
base64 <"$work/change.tar" >"$work/change.b64" || die "base64 failed"

answer="$work/answer"
raw="$work/raw"
: >"$answer"
: >"$raw"
# The sandbox holds no credential. Its egress replaces any Authorization value with the session's
# identity, and a request with no such header is refused, so a placeholder is sent.
auth="Authorization: Bearer kagent-credential-injected"
# busybox wget shows no body on an error status, so the server is asked to answer 200 with the
# real status on the first line ("status=409") and its JSON after it.
if command -v curl >/dev/null 2>&1; then
    curl -sS -o "$raw" -X POST -H "$auth" -H 'Content-Type: application/x-tar' \
        -H 'Content-Transfer-Encoding: base64' -H 'X-Kfactory-Status-In-Body: 1' \
        --data-binary "@$work/change.b64" "$url" || : >"$raw"
elif command -v wget >/dev/null 2>&1; then
    wget -q -O "$raw" --header="$auth" --header='Content-Type: application/x-tar' \
        --header='Content-Transfer-Encoding: base64' --header='X-Kfactory-Status-In-Body: 1' \
        --post-file="$work/change.b64" "$url" 2>"$work/headers" || { cat "$work/headers" >&2; : >"$raw"; }
else
    die "neither curl nor wget is available"
fi
code=$(sed -n '1s/^status=\([0-9][0-9][0-9]\)$/\1/p' "$raw")
section="$work/section"
: >"$section"
if [ -n "$code" ]; then
    # line 2 is the JSON; a conflict answer then has a line section starting "kfactory-head "
    sed '1d' "$raw" | sed '/^kfactory-head /,$d' >"$answer"
    sed -n '/^kfactory-head /,$p' "$raw" >"$section"
else
    cat "$raw" >"$answer"   # not kfactory's answer: the gateway refused, or nothing answered
fi

cat "$answer"
[ -s "$answer" ] && [ "$(tail -c 1 "$answer")" != "" ] && echo

# The workspace's blob of a path in the refused commit, or "none".
mine_of() {
    git rev-parse -q --verify "$head:$1" 2>/dev/null || echo none
}

# One conflicting file from the section: write it out, print what the agent must do, record its blob.
conflict_done() {
    case "/$cpath/" in
    *'/../'* | *'/./'* | *'//'*)
        printf 'submit: conflict: %s (not written: the path is not a plain relative path)\n' "$cpath"
        return 0
        ;;
    esac
    case $cstate in
    text)
        case $cpath in
        */*) mkdir -p "$conflicts_dir/${cpath%/*}" || die "cannot write to $conflicts_dir" ;;
        *) mkdir -p "$conflicts_dir" || die "cannot write to $conflicts_dir" ;;
        esac
        out="$conflicts_dir/$cpath"
        base64 -d <"$work/chunk" >"$out" || : >"$out"
        if [ "$(git hash-object --no-filters -- "$out" 2>/dev/null)" != "$csha" ]; then
            printf 'submit: conflict: %s: changed on the branch, but its content did not arrive intact\n' "$cpath"
            return 0
        fi
        printf '%s\t%s\t%s\n' "$csha" "$(mine_of "$cpath")" "$cpath" >>"$work/seen.new"
        printf 'submit: conflict: %s: changed on the branch; its current content (%s bytes, blob %s) is in %s\n' \
            "$cpath" "$csize" "$csha" "$out"
        merge=1
        ;;
    deleted)
        printf 'absent\t%s\t%s\n' "$(mine_of "$cpath")" "$cpath" >>"$work/seen.new"
        printf 'submit: conflict: %s: deleted on the branch\n' "$cpath"
        merge=1
        ;;
    not-a-file)
        printf 'submit: conflict: %s: is now a directory or submodule on the branch; use another path\n' "$cpath"
        ;;
    *)
        printf 'submit: conflict: %s: changed on the branch (%s bytes, blob %s); its content was not sent (%s)\n' \
            "$cpath" "$csize" "$csha" "$cstate"
        unseen=1
        ;;
    esac
}

if [ "$code" = 409 ] && [ -s "$section" ]; then
    rm -rf "$conflicts_dir"
    : >"$work/seen.new"
    bhead=-
    cstate=
    cpath=
    want_path=0
    merge=0
    unseen=0
    while IFS= read -r line; do
        if [ "$want_path" = 1 ]; then
            cpath=$line
            want_path=0
            : >"$work/chunk"
            continue
        fi
        case $line in
        'kfactory-head '*) bhead=${line#kfactory-head } ;;
        'kfactory-conflict '*)
            # shellcheck disable=SC2086
            set -- ${line#kfactory-conflict }
            cstate=${1:-} csha=${2:-} csize=${3:-}
            want_path=1
            ;;
        kfactory-end)
            [ -n "$cstate" ] && [ -n "$cpath" ] && conflict_done
            cstate=
            cpath=
            ;;
        *) [ -n "$cstate" ] && printf '%s\n' "$line" >>"$work/chunk" ;;
        esac
    done <"$section"
    # Keep what earlier refusals showed for paths this one did not name.
    : >"$work/seen.old"
    if [ -f "$seen" ]; then
        sed '1d' "$seen" | while IFS="$tab" read -r s a q; do
            found=0
            while IFS="$tab" read -r s2 a2 q2; do
                [ "$q2" = "$q" ] && found=1
            done <"$work/seen.new"
            [ "$found" = 1 ] || printf '%s\t%s\t%s\n' "$s" "$a" "$q"
        done >"$work/seen.old"
    fi
    { printf 'head %s\n' "$head"; cat "$work/seen.new" "$work/seen.old"; } >"$seen" || die "cannot write $seen"
    printf 'submit: the branch head is now %s; nothing was committed.\n' "$bhead"
    if [ "$merge" = 1 ]; then
        printf 'submit: merge your change with the branch'"'"'s current content of each file above (keep the other change; for a deleted file, decide whether it should exist), commit, and run this helper again.\n'
    fi
    if [ "$unseen" = 1 ]; then
        printf 'submit: a file whose content was not sent cannot be merged here: leave it out of your change (git checkout %s -- <path>, or git rm <path> if you added it), commit, and run this helper again.\n' "$base"
    fi
fi

case $code in
2??)
    git update-ref -m "kfactory submit" refs/kfactory/submitted "$head" ||
        die "submitted, but refs/kfactory/submitted could not be moved"
    rm -f "$seen"
    rm -rf "$conflicts_dir"
    # The server answers success with the existing head when the branch already held every file.
    if grep -q '"changed": *false' "$answer"; then
        printf 'submit: nothing changed; the branch already has this content\n' >&2
    else
        printf 'submit: accepted (%d files)\n' "$count" >&2
    fi
    exit 0
    ;;
*)
    printf 'submit: refused (HTTP %s); nothing was recorded as submitted\n' "${code:-none}" >&2
    exit 1
    ;;
esac
