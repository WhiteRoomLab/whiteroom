## 9. Linuxでの配布・実行

### 9.1 決定済み

- AWSや特定クラウドに依存せず、**Linuxにインストールして利用可能**とする。
- **実装言語はGo**とする。ストレージエンジンのコアだけは、Ada/SPARKで書く（3.6。作った。デーモンの公式ビルドが入れる）。
- コマンドの**名前は `whiteroom`** にし、9.2のコマンドは、そのサブコマンド（`whiteroom build`・`whiteroom serve public` など）にする（9.4）。
- ストレージ層のデーモン（DB デーモン。3.6）は、`whiteroom` のサブコマンドにせず、**別の実行ファイル**にする（名前は、仮に `whiteroom-db`。作った。`cmd/whiteroom-db`。9.4）。コアをcgoで入れるのは、デーモンだけにして、`whiteroom` を、cgoなしでビルドできるままにするため（3.6の「実行ファイル」）。
- `whiteroom serve public` は、**公開用の内蔵サーバー**にする（9.4・9.5。ヘッダーとCSPは6.12の122、変更を見て作り直すかは6.12の123）。

### 9.2 提案段階

- 単一バイナリ、または少数の実行ファイルで配布する。
- 実行ファイルは、cgoを使わずにビルドできる（`CGO_ENABLED=0`。3.4の「依存」）。DB デーモンの実行ファイル（9.1）は、公式ビルドでは、コアを入れて（タグ `whiteroom_core`。9.4）、cgoでリンクする（`whiteroom` は、cgoなしのまま）。配る実行ファイル（リリース）は、2つとも、静的にリンクし（`whiteroom` はcgoなしで、`whiteroom-db` は musl で）、動かすアーキテクチャーのマシンでビルドして（クロスビルドはしない）、配る先は、linux/amd64 と linux/arm64 だけにする（案。#161 の計画への答え（2026-12-06）で決めた。9.4の「リリースと配布」。6.12の126・302）。
- systemdユニットを同梱し、Linuxの標準ディレクトリ体系に合わせて配置する（デーモン・管理サーバー・公開用のサーバーの3つ。まだ書いていない。6.12の262）。
- 内蔵HTTP/HTTPSサーバーを標準とし、必要に応じてNginx/Apache/Caddy等の背後でも動作させる。
- **公開用と管理用を別プロセス・別Unixユーザー**で起動できるようにする。
  - 分け方（案。9.7）：3つのプロセスと、3つのUnixユーザーに分ける。(1) DB デーモン（`whiteroom-db serve`。3.6）：データディレクトリ（ディレクトリ0700・ファイル0600。3.4）を開く、ただ1つのプロセス。データディレクトリは、デーモンのユーザーだけのもの。2つのソケット（`writer.sock` と `reader.sock`。ファイルのモード0660）と、書き手のロックファイル（`writer.lock`。3.6の「接続」）を、ソケットディレクトリに作る。そのディレクトリは、デーモンのユーザーが、先に作り、持つ（デーモンは作らない。グループは、管理用のユーザーのグループにして、管理用のユーザーが通れるようにする。9.4の「設定の例」）。(2) 管理サーバー（`whiteroom serve admin`。書くプロセス。ビルドもその中で動く）：デーモンのソケットで繋ぎ（書き手の接続は1つ、読み手の接続は要るだけ）、出力先（ディレクトリ0755・ファイル0644。4.3）と、画像のキャッシュと、管理 API の一時ファイルのディレクトリ（`tmp`。9.4）を書く。書き手として繋げるのは、デーモンの `writerUser` のユーザーだけなので、管理用のユーザーを `writerUser` にする（9.4）。(3) 公開用のサーバー（`whiteroom serve public`。9.5）：出力先だけを読み、保存先にも、デーモンにも繋がない。そのため、データディレクトリは、デーモンのユーザーだけのもの、出力先は、管理用のユーザーが書き、公開用のユーザーが読めるものにする。管理用のユーザーの umask が 022 より厳しいと、出力先のモードが 0644・0755 より狭くなり（umaskの許す範囲で作る。4.3）、公開用のユーザーが読めない。管理サーバーが侵害されても、データディレクトリと、過去の記録には、手が届かない（3.6の「デーモンが守る規則」。その限界も同じ所）。起動は、デーモンが先で、管理サーバーが後。止めるのは、逆の順（systemdのユニットは、まだ無い。6.12の262・269）。設定の例は9.4の「設定の例」。
- `whiteroom init`、`whiteroom build`、`whiteroom rollback`、`whiteroom serve public`、`whiteroom serve admin`、`whiteroom backup`、`whiteroom doctor`、`whiteroom recover`、`whiteroom accept-loss`、`whiteroom account` などのコマンドと、デーモンの実行ファイル `whiteroom-db` を設ける（コマンドを `whiteroom` のサブコマンドにすることと、デーモンを別の実行ファイルにすることは決定済み。9.1。名前と、作ったものは9.4）。`init` は、最初の管理者のアカウントも作る（案。7.3。作った。9.4）。
- Ubuntu、Debian、Fedora、NixOSなどへの配布形式を検討する。
- 本番運用時にPHP、Node.js、外部DBサーバーなどを必須としない構成を目指す。

### 9.3 TLS・証明書（提案段階）

- 公開サイト向けにACMEによる証明書取得・自動更新機能を内蔵する。
- TLS暗号プロトコルや暗号アルゴリズムは、実績のある標準実装を採用する。
- 自前CAは公開Webサイトの標準方式にはしない。内部管理通信等の用途なら別途検討する。

独自の証明書**管理機構**は構想に残すが、独自のTLS**暗号実装**を行うことは決定していない。

### 9.4 コマンド（案）

コマンドは、2つの実行ファイルに分ける。`whiteroom`（`cmd/whiteroom`。cgoなしでビルドできる）は、サイトをビルドして公開する `whiteroom build`（4.3）と、公開中のリリースを配信する `whiteroom serve public`（内蔵サーバー。9.5）に、保存先（3.4）とアカウント（7.3）を扱うコマンド（`init`・`serve admin`・保存先からの `build`・`backup`・`doctor`・`recover`・`accept-loss`・`account`）と、リリースを戻す `rollback`（4.4）を足したもの。管理サーバー（9.6）と管理 API（9.7）は、`whiteroom serve admin` が動かす。`whiteroom-db`（`cmd/whiteroom-db`）は、ストレージ層のデーモン（3.6。公式ビルドは、ストレージエンジンのコアを入れる：下記の「`whiteroom-db`」の「ビルド」）で、デーモンを動かす `serve`、データディレクトリを作る `init`、コンパクションと回収の `compact`・`gc`、何も変えずに確かめる `check`、読めるハッシュチェーンの断絶と連番の欠落を認める `accept-break`、壊れた保存先を直す `repair`（3.6の「メンテナンスコマンド」）を持つ。データディレクトリを開くのは、`whiteroom-db` だけで、`whiteroom` のコマンドは、データディレクトリを知らず、デーモンのソケットディレクトリ（`-db DIR`。設定の `db`）に、ソケットで繋ぐ（3.6の「接続」）。この節の規則は、「決定済み」と書いたもの（9.1）のほかは、どれも仮に決めたもの（案）。issue #109 の計画への答えで決めたこと（コマンドがデーモンを指す形・データディレクトリを作る人・1つの設定ファイルを2つの実行ファイルで使うこと・一時ファイルの置き場所・起動の順）も、案（3.6）。

**名前とサブコマンド**

- 名前は `whiteroom` にする（決定済み。9.1）。リポジトリとGoのモジュール（`github.com/WhiteRoomLab/whiteroom`）と同じ名前で、コードを `cmd/whiteroom` に置くので、`go build`・`go install` で作る実行ファイルも、この名前になる。
- 9.2のコマンドは、`whiteroom` のサブコマンドにする（決定済み。9.1）。
- ストレージ層のデーモンは、`whiteroom` のサブコマンドにせず、別の実行ファイルにする（決定済み。9.1）。名前は `whiteroom-db`（案。9.1は、仮の名前としている）で、コードは `cmd/whiteroom-db`。`go list -deps ./cmd/whiteroom` に、エンジン（`internal/logdb`。その下の `internal/logdb/vfs` は出てよい）も、デーモンのサーバー（`internal/dbserver`）も出ない（`AGENTS.md`）ので、`whiteroom` は、エンジンなしの、cgoなしのビルドのまま。`whiteroom-db serve` は、Linuxだけで動く（6.12の283）。

`whiteroom` のコマンド：

| コマンド | 内容 |
| --- | --- |
| `whiteroom init [フラグ] [SITE]` | 動いているデーモンの、できたての保存先に、最初の管理者を作り、`SITE` があれば、そのサイトを取り込む（下記） |
| `whiteroom build [フラグ] [SITE]` | ディレクトリ `SITE` のサイトをビルドして、公開する（下記） |
| `whiteroom build -db DIR [フラグ] [SITE]` | デーモン（ソケットディレクトリ `DIR`）の保存先の文書と原本から、ビルドして、公開する（下記の「保存先からの `whiteroom build`」） |
| `whiteroom rollback OUT [RELEASE]` | 出力先 `OUT` の公開中のリリースを、残っている別のリリースに切り替える（下記） |
| `whiteroom serve public [フラグ] [OUT]` | 出力先 `OUT` の公開中のリリースを、内蔵サーバー（9.5）で配信する（下記） |
| `whiteroom serve admin [フラグ] [SITE]` | 管理サーバー（9.6）と管理 API（9.7）を、デーモンの保存先から動かし、保存先からビルドして公開する（下記） |
| `whiteroom backup [フラグ] DEST` | デーモンの保存先のバックアップを `DEST` に取る（下記） |
| `whiteroom doctor [フラグ] [SITE]` | デーモンの保存先の問題を調べて示す。何も直さない（下記） |
| `whiteroom recover [フラグ] -from DIR` | 修復が落としたオブジェクトと、無いか壊れた原本を、バックアップの上のデーモン（ソケットディレクトリ `DIR`）から、ハッシュが同じものだけ戻す。サーバーを止めて動かす（下記） |
| `whiteroom accept-loss [フラグ]` | バックアップにもない、失ったオブジェクトと原本を認める：現在のバージョンなどを失った文書を、読める前の版に戻すか消し、失ったものに印を付ける。`-apply` なしは、示すだけで、読み手として繋ぐ。`-apply` は、書き手として繋ぎ、サーバーを止めて動かす（下記） |
| `whiteroom account reset [フラグ] LOGIN`・`whiteroom account delete [フラグ] ID` | サーバーを止めて動かす、アカウントの復旧（下記） |
| `whiteroom version` | 版とコミットを1行で示す：`whiteroom VERSION (commit REV)`。リリースのビルドは、`-ldflags -X main.version=… -X main.commit=…` で入れる。入れないビルドは、版が `devel` で、コミットは、Goが実行ファイルに残した `vcs.revision`（変えた木は `-dirty` を付ける）、それも無ければ `unknown`。引数は取らない（取ると、使い方の誤りで、終了コード2） |
| `whiteroom help` | 使い方を示す（`whiteroom -h`・`-help`・`--help` も同じ） |

`whiteroom-db` のコマンド（下記の「`whiteroom-db`」）：

| コマンド | 内容 |
| --- | --- |
| `whiteroom-db serve [フラグ]` | データディレクトリを開き、書き手用と読み手用の2つのソケットで、止めるまで配信する。Linuxだけ |
| `whiteroom-db init [フラグ]` | データディレクトリを作る（無いか、空のディレクトリ） |
| `whiteroom-db compact [フラグ]` | ログを新しい世代に書き直し、古い世代を消し、ログイン履歴の、1年より古い記録を落とす。フォーマットバージョンを上げた後の、最初のコンパクションは、前の版のオブジェクトのファイルも、現在のバージョンに書き直す。デーモンを止めて動かす |
| `whiteroom-db gc [フラグ]` | 状態が要らないファイルを消す。デーモンを止めて動かす |
| `whiteroom-db check [フラグ]` | データディレクトリ（バックアップなど）の問題を探して示す。何も変えない。デーモンを止めて動かす |
| `whiteroom-db accept-break [フラグ]` | 監査の記録の、読めるハッシュチェーンの断絶と、連番の欠落を、認める（記録は変えない）。デーモンを止めて動かす |
| `whiteroom-db repair [フラグ]` | 壊れた保存先を、バックアップから戻さずに直す。`-apply` なしは、落とすものと失うものを示すだけで、何も変えない。`-apply -keep DIR` は、`logdb/` のバックアップを `DIR` に残してから直す。デーモンを止めて動かす |
| `whiteroom-db version` | 版とコミットと、動くエンジンの名前を1行で示す：`whiteroom-db VERSION (commit REV; engine: core\|go)`。版とコミットの入れ方と、既定は、`whiteroom version` と同じ。引数は取らない |
| `whiteroom-db help` | 使い方を示す（`whiteroom-db -h`・`-help`・`--help` も同じ） |

ビルドを止めて再開するコマンド（4.4の「ロールバック」。管理 API にはある。9.7）は、まだ無い（6.12の108・240）。`whiteroom rollback` は、出力先の `current` を切り替えるだけで、ビルドを止めない（下記）。ビルドの後にNginxに設定を読み込み直させるコマンド（6.12の113）と、バックアップそのものを戻すコマンド（`backup` の「戻す手順」。6.12の131・258）も、まだ無い。壊れた保存先を直すコマンド（`whiteroom-db repair`。下記）は、作った（#144。直さないもののうち、監査ログのハッシュチェーンの問題は、#147 で作り、失ったオブジェクトと原本を指す行は、バックアップから復元する `whiteroom recover`（下記）を、#149 で作り、バックアップにもないものを認める `whiteroom accept-loss`（下記）を、#151 で作った。6.12の290〜294）。ほかに作ったのは、ログイン履歴の古い記録を消す `whiteroom-db compact` と、読めるハッシュチェーンの断絶と連番の欠落を認める `whiteroom-db accept-break`。フォーマットバージョンを移す専用のコマンドは、作らない：`whiteroom-db compact` と `repair` が移す（#145。下記の `compact` と `repair`）。デーモンを動かしたままコンパクション・回収するコマンドも無い（3.6の「メンテナンスコマンド」。6.12の133）。

規則：

- フラグ：Goの `flag` パッケージの書き方（`-out DIR`・`-out=DIR`。`--out` も同じ）で、引数（`SITE`・`OUT`）より前に書く。引数より後ろのものは、引数とみなす（引数が多すぎる誤り（`whiteroom build: too many arguments: give at most one SITE, after the flags`）になる）。`whiteroom-db` のサブコマンドは、引数を取らない（フラグだけ。書くと、`whiteroom-db init: unexpected argument "extra": the command takes flags only` と使い方を示して、2で終わる）。
- 使い方：引数の無い `whiteroom` は、使い方を標準エラーに、`whiteroom help` は標準出力に示す。サブコマンドの `-h`（`whiteroom build -h`・`whiteroom serve admin -h`・`whiteroom account reset -h` など）は、そのサブコマンドの使い方とフラグを、標準エラーに示して、0で終わる。`whiteroom-db` も同じ（引数の無い `whiteroom-db` は、使い方を標準エラーに示して、2で終わる。`whiteroom-db help`・`-h`・`-help`・`--help` は標準出力に、`whiteroom-db serve -h` などは標準エラーに示して、0で終わる）。`whiteroom-db` の、引数の無いときと `help`・`-h` の使い方は、初めの行に、動くエンジンを示す（`engine: core` か `engine: go`。下記の「`whiteroom-db`」の「ビルド」）。使い方の文は、各コマンドの `-h` が正で、この節は、その要点と、理由を書く。
- 知らないもの：知らないコマンドには、`whiteroom: unknown command "x"` と `Run "whiteroom help" for usage.` を示す（`whiteroom-db` は、`whiteroom-db: unknown command "x"` と `Run "whiteroom-db help" for usage.`）。`whiteroom serve` の後ろには、`public` か `admin` を書く（`help`・`-h`・`-help`・`--help` には `whiteroom help` と同じ使い方を、ほかには `whiteroom serve: unknown server "x"` と `Run "whiteroom help" for usage.` を示す。`whiteroom serve` だけなら、使い方を標準エラーに示して、2で終わる）。`whiteroom account` の後ろには、`reset` か `delete` を書く（`help`・`-h`・`-help`・`--help` には、`account` の使い方を標準出力に示して、0で終わる。ほかには `whiteroom account: unknown subcommand "x"` と `Run "whiteroom help" for usage.` を示す。`whiteroom account` だけなら、使い方を標準エラーに示して、2で終わる）。
- 設定ファイル：`-config FILE` を書いたコマンドだけが読む（下記の「設定ファイル」）。`whiteroom` で `-config` を取るのは、`init`・`build`・`serve admin`・`backup`・`doctor`・`recover`・`accept-loss`・`account reset`・`account delete`。`rollback` と `serve public` は、設定ファイルを読まない。`whiteroom-db` は、7つのサブコマンドとも取る。
- パスの `..`：引数・フラグ・設定ファイルのパスの `..` は、OSと同じ順に解く（案）。`link` がシンボリックリンクなら、`link/..` は、`link` の指す先の親で、`link` のあるディレクトリではない。コマンドがパスを繋ぐとき（`SITE` の下の既定の出力先とキャッシュと一時ファイルのディレクトリ、設定ファイルのディレクトリからの相対パス、警告とエラーに示すパス）は、ディレクトリでないもの（シンボリックリンクなど）か、見られないものの後の `..` を、その前の要素と一緒に残し、ほかは文字の上で整える（`SITE` が `link/..` なら、出力先は `link/../out` で、結果の行もそう示す。`conf` がディレクトリなら、`conf/whiteroom.yaml` の `data: ../data` は `data`）。絶対パスにするとき（キャッシュのディレクトリ、`serve public` の出力先、出力先とキャッシュの比べ方（4.3））は、`..` があれば、シンボリックリンクを解いた絶対パスにする。デーモンが開くデータディレクトリのパスの `..` がシンボリックリンクの後にあれば、それを解いた絶対パスで開く（エンジンは、ファイルの名前を文字の上で繋ぐため。エンジン（3.5）のエラーに示すパスも、その絶対パスから示す）。

**終了コード**

| コード | 意味 |
| --- | --- |
| `0` | 成功（使い方を求めた `whiteroom help`・`-h` も。問題を見つけなかった `whiteroom doctor` と `whiteroom-db check`。見せたか、直した `whiteroom-db repair`（直すものが無いときも）。何も失っていないか（失ったものが、すべて印のあるもので、バックアップに無いときも）、失ったものを、残らず戻した `whiteroom recover`。何も認めるものが無いか、認めるものを示したか、認めて、残るものが無い `whiteroom accept-loss`。止める合図（Ctrl-C・SIGTERM）で止めた `whiteroom serve public`・`whiteroom serve admin`・`whiteroom-db serve`） |
| `1` | 失敗（サイトの問題、ビルドや配信のエラー、取り消したビルド、デーモンに届かない（2秒待つ）・デーモンが、30秒、何も送らない（長い要求も、デーモンの合図が、30秒、途切れたとき）・書き手の接続が別のプロセスのもの・書き手として繋げないユーザー、`whiteroom-db` がデータディレクトリを開けない・作れない・別のプロセスが開いている・同期に失敗した後、マシンを再起動していない・データディレクトリそのものに書けない（どちらも `serve`・`compact`・`gc`・`accept-break`・`repair -apply`。3.6の「同期の失敗」）・マシンのブート IDを読めない、待ち受けられない、`whiteroom doctor` と `whiteroom-db check` が問題を見つけたとき、と、確かめを動かせなかったとき、`whiteroom-db accept-break` が、切れ目を認められないとき（断る文を、標準エラーに）、`whiteroom-db repair` が、断ったか、直せなかったとき（`whiteroom-db repair: <文>` を、標準エラーに）、`whiteroom recover` が、戻せないものを残したとき（最後の行に、残る数）と、戻せなかったとき（バックアップの上のデーモンに届かない・保存先とバックアップが同じ・書き手が使用中。`whiteroom recover: <文>` を、標準エラーに）、`whiteroom accept-loss` が、直せないものを残したとき（`left` の行と、最後の行の `K things are left`）と、断ったか、失敗したとき（`-apply` で書き手が使用中・デーモンに届かない・すべての原本が無い・止める合図。`whiteroom accept-loss: <文>` を、標準エラーに。まとめの行は出ない）。`check` と、`-apply` の無い `repair` は、同期に失敗した後の同じブート時の停止マーカーを断るが、書けないデータディレクトリは断らない） |
| `2` | 使い方の誤り（引数の無い `whiteroom`・`whiteroom serve`・`whiteroom account`・`whiteroom-db`、知らないコマンド・サブコマンド・フラグ、多すぎる引数・足りない引数、範囲の外の値、データディレクトリ（`whiteroom-db`）とソケットディレクトリ（`whiteroom`・`whiteroom-db serve`）を決めていないこと、設定ファイルの問題と、設定ファイルを読めないこと、`whiteroom-db accept-break` の `-log` と `-record` の誤り（無い・値が正しくない）、`whiteroom-db repair` の `-apply` と `-keep` の、どちらか1つだけを書くこと、`whiteroom recover` の `-from` が無いこと、名前の見つからないユーザーとグループ、通らない `-url`、`-addr` と `-socket` の両方、loopback でない `-addr`、オリジンの無いソケット） |

- 使い方の誤りを2に、`-h` を0にするのは、Goの `flag` パッケージと同じ。
- 標準出力と標準エラーの読む側が終わったとき（パイプの先のプロセスが終わったときなど）：止めるまで動く3つ（`whiteroom-db serve`・`whiteroom serve admin`・`whiteroom serve public`）は、書けなくても、動き続け（書けなかったチェーンヘッドは、次の合図に、また試す）、止める合図で、0で終わる（3.6の「チェーンヘッドの出力」。#130）。ほかのコマンドは、Goの既定のまま、ふつうの Unix のコマンドと同じに、SIGPIPE で終わる（`whiteroom doctor | head -n 1` など）。
- デーモンが、接続を受けて、答えないとき（止められたプロセス・返らないディスクの読みなど）：デーモンから、30秒、何も届かない（短い要求では、答え。長い要求（`Verify`・`Commit`・`Events` の答え）では、エンジンが進んでいる間、デーモンが5秒ごとに送る合図。要求を書く間なら、1回の書き込みが、30秒で終わらないとき。3.6の「接続」の「答えを待つ時間」と「長時間リクエストの進捗通知」。#127・#136）と、クライアントが接続を閉じ、「届かない」と同じに、`whiteroom <コマンド>: <DIR>: cannot reach the daemon: the daemon has sent nothing for 30s`（書く間なら `the daemon has not read the request for 30s`）を示して、1で終わる（30〜31秒の後。`doctor` は、開くときなら、`open: <DIR>: cannot reach the daemon: the daemon has sent nothing for 30s` の問題と `1 problem found in <DIR>`。下記の例。2026-11-18に、答えない偽のデーモンに、`init`・`account reset`・`serve admin` の起動・`doctor`・`build -db`・`backup` を動かして、確かめた）。長い要求の途中で止まったデーモン（`doctor` の `Verify` と、監査の確かめ（`Events`）、保存の `Commit` の答え）も、同じ：合図が途切れて30秒で切れ、同じ文で、1で終わる（止まってから25〜31秒。2.6GBの保存先で、`doctor` の `Verify` の途中と、`backup` の位置が決まる前（#162 の前の `backup`）に、デーモンを止めると、30.67秒と30.71秒で終わった。`doctor` は、標準出力に何も出さず、`backup` は、`DEST` に何も作らなかった。2026-11-19。前は、45秒たっても動き、止める合図で `interrupted` になった。3.6の「計測結果」）。`Commit` の答えが切れたときは、書き手を繋ぎ直して確かめ、確定していなければ（`the transaction was not committed`）か、分からなければ（`it is not known whether the commit was made`）、その文を含んで、1で終わる（確定していれば、成功する）（3.6の「1回の保存の流れ」の「答えが来ないとき」）。自分の読みが返らない `doctor` の `Verify` と、監査の確かめ（`Events`）は、デーモンの中のほかの要求が動いていても、その要求の合図が途切れて30秒で切れ、同じ文で、1で終わる（#138）。順番かゲートを待つ間（順番を待つ `doctor` の `Verify`（別の `Verify` か、保存の `Commit` の `Update` の後ろ）。保存の `Commit` も、ゲートと順番を待つ）は、待つ相手の呼び出しが、保存の `Commit` は、`Update` の間の、自分の書き込み（同期など）が、返らなければ、デーモンの中のほかの要求が動いていても、合図が途切れて30秒で切れ、同じ文で、1で終わる（3.6の「接続」の「長時間リクエストの進捗通知」。6.12の267。#140）。止める合図（Ctrl-C・SIGTERM）は、30秒の上限より、いつも先に効き、`whiteroom <コマンド>: interrupted` を示して、1で終わる。
- `whiteroom doctor` は、問題があるときも、確かめを動かせなかったときも1にする。どちらかは、標準出力の最後の行と標準エラーで分かる（下記の「`whiteroom doctor`」。6.12の260）。

**設定ファイル**

環境ごとに変える値（パス・待ち受け・サイトのURL・デーモンの上限など）を、1つのYAMLのファイルに集められる（案。環境ごとの値は6.12の68）。同じファイルを、`whiteroom` にも、`whiteroom-db` にも渡せる（下記）。

- 読むのは、`-config FILE` を書いたコマンドだけ（`whiteroom` の `init`・`build`・`serve admin`・`backup`・`doctor`・`recover`・`accept-loss`・`account reset`・`account delete` と、`whiteroom-db` の `serve`・`init`・`compact`・`gc`・`check`・`accept-break`・`repair`）。既定の場所（`/etc` やホームのディレクトリなど）は無く、環境変数も読まない。`whiteroom serve public` と `whiteroom rollback` は、読まない（フラグと引数だけで足りる）。
- 形：最上位は項目のマッピング。YAMLは、スキーマファイル（6.6.8）と同じ読み手と範囲で読む（6.6.8の「YAMLの範囲（案）」。`null`・アンカー・複数行の値などは不可）。1MiBまで。`addr: 127.0.0.1:8081` は引用符なしで書ける。`[` で始まる値（`addr: "[::1]:8081"`）は、引用符で囲む。
- 項目（どれも省ける。同じ意味のフラグ・引数があり、それが勝つ）：

| 項目 | 値 | 同じものを決めるフラグ・引数 |
| --- | --- | --- |
| `data` | パス（デーモンのデータディレクトリ） | `-data`（`whiteroom-db`） |
| `db` | パス（デーモンのソケットディレクトリ） | `-db` |
| `site` | パス | 引数 `SITE` |
| `theme` | パス | `-theme` |
| `out` | パス | `-out` |
| `cache` | パス | `-cache` |
| `tmp` | パス（管理 API の一時ファイルのディレクトリ） | `-tmp`（`whiteroom serve admin`） |
| `workers` | 0以上の整数 | `-workers` |
| `memory` | 0から8796093022207の整数（MiB） | `-memory` |
| `url` | 文字列（サイトのURL。下記の「環境ごとの `url`」） | `-url` |
| `addr` | 文字列（`IPアドレス:ポート`） | `-addr` |
| `socket` | パス | `-socket` |
| `origin` | 文字列（URL） | `-origin` |
| `trustedProxies` | 文字列の並び（IPアドレスか、CIDRの範囲） | `-trusted-proxy`（繰り返す） |
| `writerUser` | ユーザーの名前か、0以上の整数 | `-writer-user`（`whiteroom-db serve`） |
| `writerGroup` | グループの名前か、0以上の整数 | `-writer-group` |
| `readerGroup` | グループの名前か、0以上の整数 | `-reader-group` |
| `maxReaders` | 1以上の整数 | `-max-readers` |
| `commitRate` | 0以上の整数（1秒あたりの回数） | `-commit-rate` |
| `minFree` | 0以上の整数（バイト） | `-min-free` |
| `minFreeInodes` | 0以上の整数（inode の数） | `-min-free-inodes` |
| `snapshotIdle` | 期間の文字列（`5m`・`0s`。0以上） | `-snapshot-idle` |
| `stall` | 期間の文字列（`30s`・`0s`。0以上） | `-stall` |
| `maxStaged` | 1以上の整数（バイト） | `-max-staged` |

- デーモンの項目（`writerUser` から `maxStaged` まで。意味は3.6の「接続」と「上限」）の、範囲と、省いたときの値（下記の「`whiteroom-db`」のフラグの既定と同じ。上限の値は、仮置き。3.6の「上限」）：

| 項目 | 範囲 | 省いたとき |
| --- | --- | --- |
| `writerUser` | ユーザーの名前か、0以上の整数 | `whiteroom-db serve` を動かすユーザー |
| `writerGroup`・`readerGroup` | グループの名前か、0以上の整数 | システムが付けるグループ |
| `maxReaders` | 1以上の整数 | 64 |
| `commitRate` | 0以上の整数。0は、制限なし | 50 |
| `minFree` | 0以上の整数。0は、空きを確かめない | 1073741824（1GiB） |
| `minFreeInodes` | 0以上の整数。0は、inode の空きを確かめない | 65536 |
| `snapshotIdle` | 期間（`5m`・`0s`）。0は、どちらもしない（スナップショットを放さず、読み手の接続も閉じない） | `5m` |
| `stall` | 期間（`30s`・`0s`）。0は、切らない | `30s` |
| `maxStaged` | 1以上の整数 | 268435446 |

- 値の決め方：フラグか引数を書けば、それ。なければ、設定ファイルの項目。なければ、本体の既定。数と期間は、フラグを書いたかどうかで決める（`-workers 0` も、設定ファイルの `workers` に勝ち、`-commit-rate 0` も、`commitRate` に勝つ）。`-trusted-proxy` を1つでも書くと、`trustedProxies` は使わない。`-addr` と `-socket` は、書いたほうだけで決め、設定ファイルの `addr` と `socket` は見ない（下記の「`whiteroom serve admin`」）。
- 相対パス：設定ファイルの中のパス（`data`・`db`・`site`・`theme`・`out`・`cache`・`tmp`・`socket`）は、そのファイルのディレクトリからのもの（`conf/whiteroom.yaml` の `data: data` は、`conf/data`。`..` は、上記の「パスの `..`」）。絶対パスは、そのまま。`socket` の、`@` で始まる値も、そのまま（`serve admin` が断る。下記）。フラグと引数の相対パスは、作業ディレクトリからのもの。ソケットのパスは、Linuxで107バイトまでなので、`db` と `socket` は、短い絶対パスにする（3.6の「接続」）。
- どのコマンドが、どの項目を使うか（`○` が使う）：

| 項目 | `whiteroom init` | `build` | `serve admin` | `doctor` | `backup`・`recover`・`accept-loss` | `account` | `whiteroom-db serve` | `whiteroom-db init`・`compact`・`gc`・`check`・`accept-break`・`repair` |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| `data` | | | | | | | ○（必須） | ○（必須） |
| `db` | ○（必須） | ○（あれば、保存先からビルドする） | ○（必須） | ○（必須） | ○（必須） | ○（必須） | ○（必須） | |
| `site` | | ○ | ○ | ○（決まらなければ、サイトを確かめない） | | | | |
| `theme` | ○（`SITE` があるとき） | ○ | ○ | ○（`SITE` があるとき） | | | | |
| `out`・`cache`・`workers`・`memory` | | ○ | ○ | | | | | |
| `tmp` | | | ○ | | | | | |
| `url` | ○（`SITE` があるとき） | ○ | ○ | ○（`SITE` があるとき） | | | | |
| `addr`・`socket`・`origin`・`trustedProxies` | | | ○ | | | | | |
| `writerUser`・`writerGroup`・`readerGroup`・`maxReaders`・`commitRate`・`minFree`・`minFreeInodes`・`snapshotIdle`・`stall`・`maxStaged` | | | | | | | ○ | |

- コマンドが使わない項目は、型と、値の範囲（文字列が空でないこと、`workers`・`memory` と、デーモンの項目の範囲）だけを確かめる。そのため、1つの設定ファイルを、どのコマンドにも、どちらの実行ファイルにも渡せる：`data` とデーモンの項目は `whiteroom-db` のもの、`db` は、どちらも読む（デーモンは、ソケットを作る所として、`whiteroom` は、繋ぐ所として）ので、デーモンと、それに繋ぐコマンドが、同じ `db` を指す。ユーザーとグループが、システムにあるかは、`whiteroom-db serve` が使うときだけ確かめる。デーモンを複数動かすとき（本番とステージング）は、`data` と `db` が違うので、デーモンごとにファイルを分ける（下記の「設定の例」）。
- 誤り：知らない項目、型の誤り（`workers: many`・文字列でない `addr` など）、範囲の外の値、空の文字列、空のファイル、YAMLの誤り、1MiBを超えるファイル、読めないファイルは、問題を標準エラーに示して、2で終わる（使い方の文は示さず、何も作らない）。問題の行は `FILE:行:列: /項目: 理由` で、値は理由に入れない（`bad.yaml:2:1: /workers: must be an integer of 0 or more`・`bad.yaml:3:1: /colour: unknown item`・`bad.yaml:3:1: /maxReaders: must be an integer of 1 or more`）。期間の項目は、文字列で、`0s` と書く（数だけの `0` や `30` は断る。`bad.yaml:4:1: /stall: must be a duration of 0 or more, such as 30s or 5m`）。YAMLの誤りは `FILE:行:列: 理由`、読めないファイルは `whiteroom build: open nope.yaml: no such file or directory` の形。`addr` と `trustedProxies` の値の誤りと、`addr` と `socket` の両方は、`serve admin` が使うときに確かめるので、行と列の無い形で、`addr` と `trustedProxies` の誤りの行には、その値が入る（待ち受けのアドレスで、秘密ではない。`badaddr.yaml: /addr: "0.0.0.0:8081" is not a loopback IP address and a port, such as 127.0.0.1:8081 or [::1]:8081`・`both.yaml: addr and socket are both given: give one of them, as the server listens on one`）。名前の見つからないユーザーとグループも、`whiteroom-db serve` が使うときに確かめるので、行と列の無い形（`usr.yaml: /writerUser: unknown user "name"`。フラグなら `whiteroom-db serve: -writer-user: unknown user "nosuchuser"` と使い方）。
- 書けないもの：実行のたびに変わる値（`-login`・`-name`・`-email`・`DEST`・`RELEASE`・`ID`・`LOGIN`・`-heads`）と、秘密（パスワードとトークン。下記の「秘密」）。秘密を書く項目は無いので、ファイルのモードと持ち主は、確かめない。
- 設定ファイルに `db` があると、`whiteroom build -config FILE` は、デーモンの保存先からビルドする（下記の「保存先からの `whiteroom build`」）。サイトのディレクトリからビルドするときは、`-config` を渡さない（項目を消すフラグは無い）。残りの論点（既定の場所・環境変数・版の項目・ファイルのモードなど）は6.12の255。

**データディレクトリと、ソケットディレクトリと、開発者のファイル**

- データディレクトリ（保存先。3.4）は、デーモン `whiteroom-db` だけが開く。`-data DIR` か、設定ファイルの `data` で、`whiteroom-db` の4つのサブコマンドに、必ず決める（既定の場所は無い）。決めないと、使い方の誤り（2）になる（`whiteroom-db serve: no data directory: give -data DIR, or data in the config file`）。`whiteroom` のコマンドは、データディレクトリを知らず、`-data` も `data` も、使わない。
- ソケットディレクトリ（デーモンが `writer.sock` と `reader.sock` と `writer.lock` を作る所。3.6の「接続」）は、`-db DIR` か、設定ファイルの `db` で、デーモン（作る所）と、デーモンに繋ぐ `whiteroom` のコマンド（繋ぐ所）に、必ず決める（既定の場所は無い）。決めないと、使い方の誤り（2）になる（`whiteroom serve admin: no database: give -db DIR, the directory of the sockets of whiteroom-db, or db in the config file`・`whiteroom-db serve: no socket directory: give -db DIR, or db in the config file`）。`init`・`serve admin`・`backup`・`doctor`・`recover`・`accept-loss`・`account` は、決めた所に繋ぎ、`build` だけは、決めなければ、サイトのディレクトリからビルドする。デーモンは、このディレクトリを作らない（`whiteroom-db serve` の前に、作っておく。デーモンのユーザーが作り、繋ぐユーザーが、そこを通り、ソケットファイルに書けるようにする。下記の「設定の例」）。デーモンを動かし直しても、このディレクトリと `writer.lock` は残す（作り直すと、書き手のロックが効かない。3.6の「接続」の「書き手のロック」）。
- 保存先を作るのは、`whiteroom-db init`（データディレクトリを作る）と、`whiteroom init`（動いているデーモンの保存先に、最初のコミットと、最初の管理者を入れる）の2つ。`whiteroom init` は、デーモンが先に動いていることが要る（下記の「`whiteroom init`」と「設定の例」）。
- 開発者のファイル（スキーマファイル `site/schema.yaml` とテーマ。6.6.8）は、保存先の外の、サイトのディレクトリ `SITE` と、`-theme`（か、設定ファイルの `theme`）から読む。`SITE` は、引数か、設定ファイルの `site`。テーマは、`-theme`、設定ファイルの `theme`、`SITE/theme` の順で決める。`serve admin` と `build` は、`SITE` の既定が `.`。`doctor` は、既定が無く、`SITE` が決まらないと、サイトを確かめない（問題にはせず、標準エラーに1行示す）。
- 保存先を使うコマンド（`serve admin`・`build -db`・`doctor`）は、`SITE` から、スキーマファイルとテーマだけを読む。`SITE` の文書（`entries/` など）は、読まない。読むのは、`init` が `SITE` を取り込むときだけで、取り込むのは、引数の `SITE` だけ（設定ファイルの `site` は取り込まない。インポートは、設定でなく、そのときに頼むものなので）。

**環境ごとの `url`**

- `-url URL` か、設定ファイルの `url` は、サイトのURL（サイト設定の `url`。6.6.8）を、そのプロセスの中だけで置き換える（案）。決め方は、`-url`（空の文字列は、書かないのと同じ）、設定ファイルの `url`、上書きなし、の順。取るのは、`init`・`build`（`-db` のときも）・`serve admin`・`doctor`。`rollback`・`backup`・`recover`・`accept-loss`・`account`・`serve public` は取らない（`-url` は知らないフラグ）。
- 確かめ：サイト設定の `url` と同じ規則（6.6.8）で確かめ、正規化はしない。通らなければ、2で終わり、標準エラーに1行だけ示す（使い方の文は示さず、値も入れない）：`whiteroom build: -url is not a valid site URL: must not end with "/"`・`whiteroom <コマンド>: url of the config file is not a valid site URL: <理由>`。ビルドは、出力先とキャッシュを作る前に、`serve admin` は、待ち受ける前に、確かめる。
- 変わるもの：ビルドが書く絶対URL（`<head>` の正規URL・言語の対応・フィード・サイトマップ・OGP。6.8）、公開するパスの基点（`https://example.com/blog` のサイトなら `/blog`。6.6.8）、リダイレクトの行き先がサイトの中かどうかの判断（自分に戻るもの・ループ。6.6.6・6.6.8）、リリースの名前（4.3）。保存の操作（`serve admin` の API が保存する文書）の検証と、`doctor`・`init` の検証も、上書きしたURLで動く。
- 変わらないもの：保存してある設定の文書。管理 API の `GET /api/settings` は、保存してある `url` を返し、`PUT /api/settings` は、書かれた `url` を保存する。サーバーは、上書きしたURLで、ビルドし続ける。文書の中に書いた絶対URL（リダイレクトの `to`、著者のリンクなど）も変わらない：本番のURLで書いたリダイレクトは、上書きの下では、サイトの外へのリダイレクトになる（ステージングのサイトから、本番へ転送する）。サイトのURLのパスについての警告（NginxとApacheの設定に書けないパス。6.6.6）の場所は、上書きしても、設定の文書の `/url`。
- `doctor` と `init` は、`SITE` があるときだけ使う（`SITE` なしの `-url` は、使い方の誤り。設定ファイルの `url` は、`SITE` が決まらなければ見ない）。`backup`・`recover`・`accept-loss`・`account` は、設定ファイルの `url` を、型と、空でないことだけ確かめる。
- 用途：同じ保存先（か、そのバックアップ）から、本番とステージングのサイトを作る（下記の「設定の例」）。同じ文書と同じ上書きなら、同じ名前のリリースができる（バックアップから復元した保存先でも）。上書きしたURLを、管理 API と管理画面で示すことは、まだ無い（6.12の256）。

**パスワードの入力**

- パスワードは、標準入力だけから読む（`init`・`account reset`）。引数・フラグ・環境変数・設定ファイルでは受け取らない（シェルの履歴と `ps` に残るため）。読んだパスワードは、標準出力・標準エラー・ログ・エラーメッセージに出さない（下記の「秘密」）。パスワードの規則（長さなど）は7.3。
- 端末（Linux）：促しを標準エラーに書き（`init` は `Password: ` と `Password (again): `。`account reset` は `New password for LOGIN: ` と `New password for LOGIN (again): `）、エコーを止めて読む。2回が合わなければ、聞き直す。パスワードの問題（短すぎるなど）も、聞き直す。聞くのは、合わせて3回まで（`no password was accepted in 3 tries`）。止める合図（Ctrl-C）で、端末の設定を戻して、終わる（Ctrl-\・Ctrl-Z では、戻さない。6.12の265）。端末の設定は、標準ライブラリの `syscall` の `ioctl` で変える（外部のモジュールは使わない。1.2）。
- パイプとファイル（端末でない標準入力）：最初の1行（行末の `\n` か `\r\n` は除く。8192バイトまで）。空の行は `no password was read from the standard input`、長すぎる行は `the password is longer than 8192 bytes` で、1で終わる。聞き直さず、パスワードの問題は、1行で示して、1で終わる（`whiteroom init: the password: too short: 6 characters (min 15)`）。行が来る前に、止める合図（SIGINT・SIGTERM）が来たら、待たずに、`interrupted` を示して、1で終わる。パスワードは、端末で打つか、権限0600のファイルを標準入力に渡す（`< FILE`）。
- Linuxのほかの OS の端末からは、読まずに断る（`cannot read a password without echo from a terminal on this OS: give it on the standard input from a pipe or a file`）。パイプとファイルは使える（6.12の253）。

**`whiteroom build`**

```text
whiteroom build [-config FILE] [-db DIR] [-out DIR] [-cache DIR] [-theme DIR] [-workers N] [-memory MiB] [-url URL] [SITE]
```

サイトのディレクトリ `SITE` のサイトを、このプロセスの中でビルドして（4.3）、出力先に公開する。デーモンのソケットディレクトリを決めたとき（`-db DIR` か、設定ファイルの `db`）は、デーモンの保存先からビルドする（下記の「保存先からの `whiteroom build`」）。

| 引数・フラグ | 内容 | 省略したとき |
| --- | --- | --- |
| `SITE` | サイトのディレクトリ（4.3の「サイトのディレクトリ」） | 設定ファイルの `site`、無ければ `.`（作業ディレクトリ） |
| `-config FILE` | 設定ファイル（上記） | 読まない |
| `-db DIR` | デーモンのソケットディレクトリ。決めると、そのデーモンの保存先からビルドする（下記の「保存先からの `whiteroom build`」） | 設定ファイルの `db`、無ければ、サイトのディレクトリからビルドする |
| `-out DIR` | 出力先のディレクトリ（4.3の「出力先」） | 設定ファイルの `out`、無ければ `SITE/out` |
| `-cache DIR` | 画像のキャッシュのディレクトリ（4.3の「画像のキャッシュ」） | 設定ファイルの `cache`、無ければ `SITE/cache` |
| `-theme DIR` | `SITE/theme` の代わりに使うテーマのディレクトリ（5.4.1） | 設定ファイルの `theme`、無ければ `SITE/theme` |
| `-workers N` | ページのレンダリングなどを、同時に行う数。0以上 | 設定ファイルの `workers`、無ければ `0`（Goの `GOMAXPROCS` の値） |
| `-memory MiB` | 画像のファイルを作るときの、メモリの見積もりの上限（6.6.2）を、MiBで。0から8796093022207まで（バイトにして、64ビットの整数に入る数） | 設定ファイルの `memory`、無ければ `0`（1024MiB） |
| `-url URL` | サイト設定の `url` の代わりに使うURL（上記の「環境ごとの `url`」） | 設定ファイルの `url`、無ければ上書きしない |

規則：

- 既定の置き場所：出力先とキャッシュは、既定では、サイトのディレクトリの中に並べる（キャッシュは、出力先の中には置けない。4.3の「画像のキャッシュ」）。サイトのディレクトリは、4.3の表に無いもの（`out/`・`cache/` も）を無視するので、サイトのディレクトリで `whiteroom build` とするだけで、ビルドし直せる。キャッシュのディレクトリの扱い（プレビューと本番のビルドで分けるかなど）は6.12の104。
- 相対パス：`-out`・`-cache`・`-theme` の相対パスは、作業ディレクトリからのもの（`SITE` からではない）。
- `-theme`：サンプルサイト（6.11。`internal/build/testdata/site/`）は `theme/` を持たず、サンプルテーマ（`internal/theme/testdata/example/`。5.4.9）でビルドするため。テーマを作るときに、サイトにコピーせずに試すのにも使える。`-theme` のときは、`SITE` の `theme/` を読まない（無くてもよい）。
- 範囲：負の `-workers` と、範囲の外の `-memory` は、使い方の誤り（2）にする（`whiteroom build: -workers -1 is out of range (0 or more)`、`whiteroom build: -memory -1 is out of range (0 to 8796093022207)`）。
- 同じプロセス：テーマを適用するビルドを、別のプロセスで動かして、時間とメモリに上限をかけること（5.3）は、まだしない（いまのテーマは、開発者が書くもの）。止めるのは、取り消し（下記の「ビルドの取り消し」）だけ。
- サイトのURL：ビルドは、サイト設定の `url`（6.6.8）のまま書く。`-url` か、設定ファイルの `url` を書いたときだけ、その値で書く（上記の「環境ごとの `url`」。環境ごとの値は6.12の68）。ページのリンクと、CSS・画像のURLは、パスで書く（6.5.2・5.4.4）ので、手元の `whiteroom serve public`（下記）でも、ページを開いて、たどれる。本体が `<head>` に書くURL（正規URL・言語の対応・フィード・アイコン・OGP・構造化データ。6.8）と、フィードとサイトマップの中のURL（6.8）は、サイトのURL（上書きしなければ、`https://example.com/` など）のまま。

**ビルドの前の確認**

- ビルドを始める前に、`SITE` を開き、サイト設定の2つのファイル（`site/settings.json`・`site/schema.yaml`）を読み、テーマのディレクトリを開く。できなければ、ビルドを始めずに、そのエラー（下記の「ビルドの出力」）を示して、1で終わる（`site/schema.yaml: missing file` と `site/settings.json: missing file`、`theme: missing directory`、`whiteroom build: open nope: no such file or directory`）。
- ビルドは、初めの段階で、出力先とキャッシュのディレクトリを作る（4.3の「段階」の1）。先に確かめるのは、サイトでないディレクトリで動かしたときに、そこに `out/` と `cache/` を作らないため。

**ビルドの出力**

- 警告とエラー：サイトの問題（警告と、ビルドを止めた問題）は、標準エラーに、4.3の「エラーと警告」の形と順のまま、1行に1つ示す。ファイルは、作業ディレクトリからのパスにする（`SITE` の後ろに、サイトのディレクトリからのパスを続ける。`-theme` のときは、`theme` と `theme/` の下のパスを、そのディレクトリからのパスにする）ので、示したパスで、そのファイルを開ける。`SITE` が `.` なら、4.3のとおりの行になる。警告とエラーは同じ形で、前に `warning:` などを付けない（警告の数は、結果の1行で示す。警告では、ビルドを止めない。どの警告で止めるかは6.12の82）。例（リポジトリの直下で、`whiteroom build -theme internal/theme/testdata/example -out /tmp/sample/out -cache /tmp/sample/cache internal/build/testdata/site` としたときの警告の一部）：

```text
internal/build/testdata/site/menus/mnu_01JC0000000000000000000002.json:5:3: /location: the theme has no location "sidebar"; the menu is left out
internal/theme/testdata/example: no translation in en for the key "postedBy"; pages in en use its text in ja, the default language of the theme
```

- ほかのエラー：サイトの問題でないもの（4.3の「エラーと警告」の「ほかのエラー」）は、前に `whiteroom build: ` を付けて示す（`whiteroom build: another build is running in out`）。まとめたエラー（ビルドの作ったものでない、出力先のファイルなど。4.3の「出力先」）は、1つずつ1行に示す。
- 結果：公開したら、標準出力に、結果（4.3の「渡すものと結果」）を1行で示す。`current` を切り替えたとき（`Changed`）は1行目、同じリリースが、すでに公開中だったときは2行目の形にする。

```text
published release <名前> in <出力先>: <P> pages, <F> files, <W> warnings
release <名前> in <出力先> is already published: <P> pages, <F> files, <W> warnings
```

- `<P>` は書いたページの数（`Pages`）、`<F>` は公開ディレクトリのファイルの数（`Files`）、`<W>` は警告の数（警告が無ければ、`, <W> warnings` を書かない）。1のときは、単数にする（`1 warning` など）。出力先は、渡したもの（既定では、`SITE` の後ろに `out` を続けたもの。`SITE` が `.` なら `out`）。
- 公開の後の失敗（4.3の「リリースと切り替え」）では、警告と結果の1行の後に、エラーを示して、1で終わる。ほかの失敗では、エラーだけを示し（ビルドは、失敗したときに結果を返さないので、警告も示さない。4.3の「渡すものと結果」）、標準出力に何も書かない。

**ビルドの取り消し**

- Ctrl-C（SIGINT）か SIGTERM で、ビルドを取り消す（4.3の「段階」の取り消し）。取り消したビルドは、`whiteroom build: interrupted` を示して、1で終わる。出力先は、前のままにする（4.3の「失敗したとき」）。`current` を切り替えた後は、取り消さずに、公開を終えて、結果を示す（4.3）。
- 2回目のシグナルでは、取り消しを待たずに、すぐに終わる（残った一時のものは、次に成功したビルドが消す。4.3の「出力先」）。

**`whiteroom serve public`**

```text
whiteroom serve public [-addr ADDR] [OUT]
```

出力先 `OUT` の公開中のリリースを、止めるまで、内蔵サーバー（9.5）で配信する。公開用のサーバー（9.2。決定済み。9.1）で、手元での確認にも使う。出力先は読むだけで、何も書かない。

| 引数・フラグ | 内容 | 省略したとき |
| --- | --- | --- |
| `OUT` | 出力先のディレクトリ（4.3の「出力先」） | `out`（サイトのディレクトリで `whiteroom build` としたときの出力先） |
| `-addr ADDR` | 待ち受けるTCPのアドレス（`host:port`。`:8080` は、すべてのインターフェース。ポートの `0` は、空いているもの） | `127.0.0.1:8080`（同じマシンからだけ開ける） |

規則：

- 起動：出力先が無いとき（`whiteroom serve public: open /srv/site: no such file or directory`）、公開中のリリースが無いとき（`whiteroom serve public: no release is published in /srv/site`）、そのリリースが正しくないとき（`current` がリリースを指さない、`server.json` を読めないか正しくないなど。9.5）、待ち受けられないとき（`whiteroom serve public: listen tcp 127.0.0.1:8080: bind: address already in use`）は、配信を始めずに、1で終わる。出力先のエラーでは、出力先を絶対パスで示す（`..` があれば、シンボリックリンクを解いたもの。上記の「パスの `..`」）。
- URL：待ち受けを始めたら、標準出力に、開くURLを1行で示す（`serving out at http://127.0.0.1:8080/`）。ホストとポートは、待ち受けたもの（ポートの `0` は、決まった番号にする。`0.0.0.0`・`::` は、`localhost` にする）。パスは、公開中のリリースのサイトのURLのパス（`server.json` の `base`。6.6.6）で、`/blog` のサイトでは `http://127.0.0.1:8080/blog/` になる（ASCII以外の文字・空白・制御文字のバイトは、16進の大文字でエンコードする）。示すのは起動のときだけで、後のビルドでサイトのURLのパスが変わっても、示し直さない。
- 作り直さない：変更を見て、ビルドし直すことはしない。`whiteroom build` で公開し直すと、起動し直さなくても、次のリクエストから、新しいリリースを配信する（9.5）。手元での作業のために、変更を見て作り直すかは6.12の123。
- 止める：Ctrl-C（SIGINT）か SIGTERM で、待ち受けをやめ、処理中のリクエスト（ダウンロードの途中のものも）が終わるのを10秒まで待って（終わらないものは、接続を閉じる）、何も示さずに、0で終わる。2回目のシグナルでは、すぐに終わる。
- 標準エラーには、リクエストのエラーを記録する（9.5の「エラーの記録」）。
- 設定ファイルは読まない（`-addr` だけ）。待ち受けは、既定で `127.0.0.1:8080`（管理サーバーの既定は `127.0.0.1:8081`。下記）。

**`whiteroom-db`**

```text
whiteroom-db serve [-config FILE] [-data DIR] [-db DIR] [-writer-user USER] [-writer-group GROUP] [-reader-group GROUP] [-max-readers N] [-commit-rate N] [-min-free BYTES] [-min-free-inodes N] [-snapshot-idle DURATION] [-stall DURATION] [-max-staged BYTES]
whiteroom-db init [-config FILE] [-data DIR]
whiteroom-db compact [-config FILE] [-data DIR]
whiteroom-db gc [-config FILE] [-data DIR]
whiteroom-db check [-config FILE] [-data DIR]
whiteroom-db accept-break [-config FILE] [-data DIR] -log LOG -record N
whiteroom-db repair [-config FILE] [-data DIR] [-apply -keep DIR] [-truncate] [-drop-unreadable-records]
whiteroom-db version
```

DB デーモン（3.6）の実行ファイル。データディレクトリ（3.4）を開く、ただ1つのプロセスで、`whiteroom` の `init`・`serve admin`・`recover`・`accept-loss -apply`・`account` は書き手として（`recover` は、バックアップの上のデーモンには、読み手として）、`build -db`・`backup`・`doctor`・`accept-loss`（`-apply` なし）と、管理サーバーの読みは、読み手として、ソケットで繋ぐ。`serve` は、Linuxだけで動く（相手のUnixユーザーを、OSから受け取るため。6.12の283）。値の決め方は、`whiteroom` と同じ：フラグ、設定ファイルの項目、既定の順（上記の「設定ファイル」）。

ビルド（案。#112 の計画への答え（2026-12-06）で決めた。3.6の「実行ファイル」）：公式ビルドは、ストレージエンジンのコア（Ada/SPARK。3.6）を入れる。GNAT とcgoのCコンパイラーが要るので、開発シェルの `.#core`（`nix develop .#core`。GNAT・gprbuild・GNATprove・z3・cvc5。GNATは `PATH` の最後に置き、cgoのCコンパイラーは、既定のシェルと同じ）の中で、リポジトリの直下から、次のとおりにする（これは、手元で動かすためのビルドで、glibcに動的にリンクし、インタープリターは `/nix/store` を指すので、ほかのマシンには持っていけない。配るビルドは、下記の「リリースと配布」）：

```text
sh internal/logdb/core/build.sh
go build -tags whiteroom_core -o whiteroom-db ./cmd/whiteroom-db
```

`build.sh` は、gprbuild でコアを作り、`ld -r --whole-archive` で、1つのオブジェクト `internal/logdb/core/wrcore_linux_<GOARCH>.syso`（約464KiB）にする（きれいな状態から約10秒。リポジトリに入れない）。ビルドの形は、タグ `whiteroom_core` で選び、`go build` が、その `.syso` を、デーモンにリンクする（`linux` と cgo だけ。`build.sh` は、`GOARCH` が、ホストと違えば断る：クロスビルドはしない。aarch64 の `.syso` は、aarch64 のマシンで作る〔CIの `core-arm64`・`core-tests-arm64`。3.6の「テスト」〕。下記の「リリースと配布」）。デーモンの実行ファイルに入るコアの側のものは、コアのオブジェクト1つで、GNATのランタイムは、入らない（3.6の「ランタイム」）。コアの CRC-32C は、x86-64 の SSE4.2 と aarch64 の `crc32c` 命令を持つ CPU では、大きいバッファを、`ada/c/crc_hw.c`（証明の外のC。x86-64 は PCLMULQDQ で結ぶ3本の流れ、aarch64 は1本の流れ）で計算し、持たない CPU では、証明した slicing-by-8 で計算する（6.12の306・307）。タグの無いビルド（`go build ./cmd/whiteroom-db`・`CGO_ENABLED=0`・Linuxのほかの OS）は、コアに触れず、GNATも要らず、Go 版エンジンで動く（断らない）。動くエンジンは、起動メッセージと、使い方の初めの行（`engine: core` か `engine: go`）に出る：`whiteroom-db help` で、ビルドを確かめられる。`whiteroom` は、どちらのビルドでも、コアにも、エンジンにも依らない（cgoなしのまま）。

`serve`：

| フラグ | 内容 | 省略したとき |
| --- | --- | --- |
| `-config FILE` | 設定ファイル（上記。`data`・`db` と、デーモンの項目を使う） | 読まない |
| `-data DIR` | 開くデータディレクトリ（`whiteroom-db init` が作ったもの） | 設定ファイルの `data`（必須） |
| `-db DIR` | `writer.sock` と `reader.sock` を作るディレクトリ。あらかじめ、あること | 設定ファイルの `db`（必須） |
| `-writer-user USER` | 書き手として繋げるUnixユーザー（名前か数） | 設定ファイルの `writerUser`、無ければ、デーモンを動かすユーザー |
| `-writer-group GROUP` | `writer.sock` と `writer.lock` のグループ（名前か数） | 設定ファイルの `writerGroup`、無ければ、システムが付けるグループ |
| `-reader-group GROUP` | `reader.sock` のグループ（名前か数） | 設定ファイルの `readerGroup`、無ければ、システムが付けるグループ |
| `-max-readers N` | 同時に繋げる読み手の数。1以上 | 設定ファイルの `maxReaders`、無ければ `64` |
| `-commit-rate N` | 書き手が、1秒に確定できる回数。0は、制限なし | 設定ファイルの `commitRate`、無ければ `50` |
| `-min-free BYTES` | 書き込みの後に、データディレクトリのファイルシステムに残る空きの下限。0は、確かめない | 設定ファイルの `minFree`、無ければ `1073741824` |
| `-min-free-inodes N` | ファイルを作りうる書き込みの後に、データディレクトリのファイルシステムに残る inode の空きの下限。0は、確かめない。inode を数えないファイルシステム（btrfs など）では、確かめない | 設定ファイルの `minFreeInodes`、無ければ `65536` |
| `-snapshot-idle DURATION` | 何も送らない接続の、スナップショットを放すまでの時間と、スナップショットを持たない読み手の接続を、答えずに閉じるまでの時間（書き手の接続は閉じない。3.6の「上限」。#129）。0は、どちらもしない | 設定ファイルの `snapshotIdle`、無ければ `5m` |
| `-stall DURATION` | 要求の途中で進まない接続を、切るまでの時間。0は、切らない | 設定ファイルの `stall`、無ければ `30s` |
| `-max-staged BYTES` | `Commit` の前に、書き手が置けるオブジェクトの合計。1以上 | 設定ファイルの `maxStaged`、無ければ `268435446` |

規則：

- 上限：値は、仮置き（3.6の「上限」。見直しは6.12の267）。フレーム・`Commit` の大きさ・オブジェクトと原本の大きさは、エンジンと文書の上限に結びついているので、フラグも、設定の項目も無い。既定は、フラグの説明にも書く。デーモンが相手に伝える（`Hello` の答え）上限は、フレーム・`Commit`・オブジェクトと原本・置いたオブジェクトの合計（`-max-staged`）・キーだけ（3.6）。範囲の外の値は、使い方の誤り（2）：フラグは `whiteroom-db serve: -commit-rate: must be an integer of 0 or more` と使い方、設定ファイルの項目は `FILE:行:列: /項目: 理由`（上記の「設定ファイル」）。
- ユーザーとグループ（案）：`-writer-user` のユーザーだけが、書き手用のソケットに書き手として繋げる。デーモンは、繋いだ相手のユーザーを、OSから受け取って（Linuxの `SO_PEERCRED`）確かめる。別のユーザーが繋ぐと、`the user 1000 is not the writer of this daemon` で断る（`whiteroom init`・`account`・`recover`・`accept-loss -apply`・`serve admin` は、すぐにこの文で、1で終わる。読み手用のソケットは、相手のユーザーを見ず、`whiteroom doctor`・`backup`・`accept-loss`（`-apply` なし）は動く）。ソケットファイルのモードは0660で、`-writer-group`・`-reader-group` を書けば、そのグループにする（`chown`）。ソケットディレクトリのモードと持ち主は、変えない。名前のユーザー・グループがシステムに無ければ、`whiteroom-db serve: -writer-user: unknown user "x"`（`unknown group "x"`）で、2で終わる。
- 起動の順（失敗したら、そこで止め、開いたものを閉じて、1で終わる。フラグと設定ファイルの誤りは2）：フラグと設定ファイル → ソケットディレクトリがあること（無ければ `whiteroom-db serve: DIR: the directory of the sockets does not exist; make it first, which serve does not`。ディレクトリでなければ `…: not a directory; the sockets are made in a directory that exists`）→ データディレクトリを開く（始めに、マシンのブート ID（Linux の boot ID）を読み、読めなければ、`whiteroom-db serve: cannot read the boot ID of the machine: …; whiteroom-db needs it to know whether the machine has restarted since a sync failed` で失敗する。`logdb/` と `files/` があることを確かめた後、同期に失敗した後の停止マーカー `data/stopped` を確かめる：停止マーカーのIDが、いまのマシンのIDと同じなら（マシンを再起動していない）、`whiteroom-db serve: data: a sync failed at 2026-11-23T08:49:00Z (sync data/logdb/log/…: input/output error), and the machine has not restarted since; restart the machine before starting whiteroom-db on this directory again` で、停止マーカーが読めなければ、`whiteroom-db serve: data/stopped: the mark of a failed sync has no boot ID that this program can read; restart the machine if it has not restarted since the sync failed, and then remove the mark` で、エンジンを開く前に、何も変えずに失敗し、ソケットファイルも、`writer.lock` も作らない（3.6の「同期の失敗」）。停止マーカーの後に、データディレクトリそのものに、このユーザーが書けるかを確かめ（`access(2)` の `W_OK`。ファイルは作らない）、書けなければ、`whiteroom-db serve: data: whiteroom-db cannot write in the data directory (permission denied); it must be able to leave the mark of a failed sync there: give the directory to the user of the daemon` で、同じに、エンジンを開く前に、何も変えずに失敗する。前のブート時の停止マーカーは、エンジンを開いた後に消し、ログに1行書く（下記の「標準エラーに書くもの」）。エンジンの書くロック。別のプロセスが開いていれば、約2秒待って、`whiteroom-db serve: data/logdb: another process holds the writer lock` で失敗する。`logdb/` が無ければ `whiteroom-db serve: emptydir/logdb: missing directory`。保守が動いていれば、すぐに `maintenance is running`）。ロックを取った後に、`files/` の、途中で止まった原本の一時ファイルを消す（3.4の「原本」）→ 書き手のロックファイル（`writer.lock`）を、無ければ作る（モード0660、グループは `-writer-group`。止めても消さない。ふつうのファイルでなければ、`whiteroom-db serve: DB/writer.lock: not a regular file; it is the lock of the writer` で、別のユーザーのファイルなら、`whiteroom-db serve: chmod DB/writer.lock: operation not permitted` で失敗する）→ ソケットを作る（古いソケットファイルは、置き換える。ほかのプロセスが待ち受けていれば、失敗する。そのとき、この起動が作ったロックファイルは消す）。
- 起動メッセージ：2つのソケットを作ったら、標準出力に1行（`serving the data directory DATA on the sockets in DB (writer: user N; engine: E)`）。`DATA` と `DB` は、フラグか設定ファイルの値のまま、`N` は、書き手のユーザーの番号、`E` は、動くエンジン（コアを入れたビルドは `core`、ほかは `go`。上記の「ビルド」）。この節の例の起動メッセージは、すべて、コアを入れたビルドの形（`engine: core`）に直した（2026-12-06）。管理サーバーと、ほかのコマンドは、この後で動かす（下記の「設定の例」）。
- 標準エラーに書くもの（3.6の「チェーンヘッドの出力」）：(1) チェーンヘッドの行（日時なし。7.4）：`audit head <ログ> <番号> sha256:<16進数>`。起動のとき（記録のあるログのすべて）、1分ごと（変わったものだけ）、止めるときに書く。標準エラーを journald などに残して、保存先の外の頭にする（`whiteroom doctor -heads` で照らす。下記。6.12の236）。保存先を作ったばかりで、記録が無いうちは、書かない。(2) ログの行（日時つき）：空きを読めない（`cannot read the free space (…)`）、同期に失敗して、書くのを止めた（`the store has stopped after a sync failed (…); writes are refused until the daemon is started again after a restart of the machine`）、チェーンヘッドを読めない・書けない（`cannot read the heads: …`・`cannot write a head: …`）、同期に失敗して止まったときに、印を残せなかった（`cannot leave the mark data/stopped (…); do not start the daemon on data again before the machine restarts`）、マシンを再起動した後の起動が、前の印を消した（`data: a sync failed at 2026-11-23T08:49:00Z (sync data/logdb/log/…: input/output error) before the machine restarted; the mark data/stopped is removed: check the store with whiteroom doctor`）、前の印を消せなかった（`cannot remove the mark data/stopped: …`）。行に、キーも、値も入らない。書けなくても（読む側の終わったパイプでも）、デーモンは止まらず、終了コードも変わらない（上記の「終了コード」）。
- 止める：Ctrl-C（SIGINT）か SIGTERM で、待ち受けを閉じ（ソケットファイルも、ここで消える。書き手のロックファイルは残る）、動いている要求が終わるのを10秒まで待ち、最後のチェーンヘッドを書き、エンジンを閉じて、0で終わる。2回目のシグナルでは、待たずに、すぐに終わる。強制終了（SIGKILL・電源の断）では、ソケットファイルが残る（次の起動が、古いものとして置き換える）。止めるのは、管理サーバーと、書くコマンドの後（下記の「設定の例」）。
- 動かし続ける間：デーモンは、データディレクトリごとに1つ。書き手は1つ：書き手のコマンドは、動いている間、書き手のロックを持ち、別の書き手は、約2秒待って、`DB: another process is connected as the writer` で失敗する（デーモンの `busy` も、同じ文。3.6の「接続」）。同期に失敗したときは、そのデーモンは、書くのを止め（読みは続く。プロセスは終わらないので、systemd の `Restart=always` も、再起動しない）、データディレクトリに印を残す（3.6の「同期の失敗」）：マシンを再起動するまで、`serve`・`compact`・`gc`・`accept-break`・`repair` は、そのデータディレクトリを、上記の「起動の順」の文で断る（終了コード1。`check` と、`-apply` の無い `repair` も、同じ文で断る。`Restart=` で起動し直す仕組みは、起動の回数の上限の後に、ユニットを失敗にする）。マシンを再起動してから、起動し直す（3.5の「運用の制約」）：その起動が、印を消して、ログに1行書くので、`whiteroom doctor` で、保存先を確かめる。印は、マシンを再起動する前に、手で消さない。

`init`・`compact`・`gc`・`check` は、`-config FILE` と `-data DIR` だけを取る（`data` を使う）。`accept-break` は、この2つに、`-log LOG` と `-record N` を、`repair` は、`-apply`・`-keep DIR`・`-truncate`・`-drop-unreadable-records` を、足す：

- `init`：データディレクトリを作る。無いか、空のディレクトリで、親が無ければ作り、作った名前を同期する（3.4の「作る」）。作るのは、`files/` と、コミットの無い `logdb/` だけで、最初のコミットは、書き手が作る（`whiteroom init`）。成功したら、標準出力に `created the data directory DATA`。空でなければ、何も作らずに、`whiteroom-db init: data: not empty; a new data directory needs a missing or empty directory` で、1で終わる。作った後の失敗（書き込みの失敗など）は、作ったものを消さない：`DATA` を空にしてから、やり直す。
- `compact`：いまの状態を、新しい世代のログに書き直して、古い世代を消し、ログイン履歴の、1年より古い記録を落とす（案。#70 の計画への答え（2026-11-23）で決めた。ほかには、何も落とさない（削除が足すもの、新しいハッシュチェーンの開始点と、削除のイベントと、印を除く）：アクティビティログの記録も、表も、オブジェクトも、残る。期間は、設定で変えられない。古さの決め方・順・止まる所は、3.6の「メンテナンスコマンド」の「`compact` が落とすもの」。7.4の「保持期間と個人情報」）。フォーマットバージョンを上げた後の、最初のコンパクション（古い世代のセグメント1が、前の版のもの）は、前の版のオブジェクトのファイルも、現在のバージョンに書き直す（案。#145 の計画への答え（2026-12-01）で決めた）。書き直せないもの（無い・読めない・壊れている・読まない版・ハッシュの違うもの）があれば、標準エラーに `whiteroom-db compact: <理由>` を示して、1で終わり、保存先は、古い世代のまま、使い続けられる（それまでに書き直したファイルは、書き直したまま。書き直しは、新しい世代を作る前なので、作りかけの新しい世代は、残らない（案。#145 のレビューの後））：壊れたもの（理由の終わりに `; a repair drops it`）は、`whiteroom-db repair -apply` が落とし、OSの一時的なエラー（`input/output error` など）は、もう1度 `compact` を動かし、読まない版のファイルは、その版を読むプログラム（前のリリース）の修復で直す（3.5の「残る危険」）（案。#145 のレビューの後）。コミットの無い保存先の `compact`：世代1でレコードの無いもの（`whiteroom-db init` が作る）は、セグメント1を、現在のバージョンのものに置き換え、修復が書いた、ベースのある世代は、新しい世代にコンパクションする（案。#145 のレビューの後）。フォーマットバージョンを上げるリリースを入れる前には、`compact` を動かす（3.4の「エンジンと設定」）。標準出力は、成功したとき、`compacted DATA`。続けて、次の行が、あるときだけ付く（この順）：(1) テーブルスキーマのバージョンが11より古い保存先は、何も落とさず、`kept the login records older than one year: the store has the table schema S, and the first writer that connects through whiteroom-db serve (whiteroom serve admin, for one) upgrades it to 11`（書き手が繋ぎ、テーブルスキーマのバージョンを11にした後に、もう1度 `compact` する。#147 で、版が9から10に、#151 で、10から11になったので、版9と版10の保存先も、書き手が繋ぐまで、落とさない）。(2) 落としたとき、`deleted the login records A to B, from before TIME`（A と B は、今回消した記録の番号。TIME は、切り捨ての時刻。UTC。RFC 3339。秒まで）。前の `compact` が、途中で止まって残した記録は、次の `compact` が、古さによらず、落とし（A と B に含まれる）、TIME は、残りだけで、その削除のイベントがあるときは、その削除の切り捨ての時刻：落とすのは、残りが、番号が続き（穴か承認済みの連番欠落が、間にあっても、通す。行は、続いてもよい）、最後がハッシュチェーンの開始点の1つ前で、そのハッシュが合うときだけ（行が、ハッシュチェーンの開始点の記録 K を覆うときは、K-1 のハッシュが無いので、比べない（案。#147 のレビューへの答え（2026-11-25）で決めた）。削除のイベントは、要らない。案。#147 の計画への答え（2026-11-25）で決めた）。その削除のイベントが無く、残りだけを落としたときは、`deleted the login records A to B, which the deletion of the records before record K at TIME left; the store has no event of that deletion`（TIME は、ハッシュチェーンの開始点の行の時刻。K は、ハッシュチェーンの開始点の最初の記録で、穴か承認済みの連番欠落が間にあるときは、B+1 でない）。残りと、新しい切り捨ての記録を、一緒に落とし、そのイベントが無いときは、`deleted … from before TIME` の行の次に、`the records A to M among them were left by the deletion of the records before record K at TIME; the store has no event of that deletion` を書く（A は、落とした記録の最初。M は、落とした残りの最後）（案。#147 のレビューへの答え（2026-11-25）で決めた）。合わなければ、証拠として残し、(3) で言う。歩きが、最初の記録 K で止まるときも、残りは落とし、(2) の行の後に、(3) の行が続く。印の無いコミットの記録は、ログで、その後に来る最初のコミットマーカーのタイムスタンプで、古さを決める（その後に印が無ければ、そこで止まり、書かない：3.6の「メンテナンスコマンド」）。(3) 落とすのを、続かない記録か、記録でないイベント（`VerifyAudit` が、記録として読めないもの）か、読めないハッシュチェーンの行か、残りが合わないことで、止めたとき、`the deletion of login records stopped at WHERE; check the store with whiteroom doctor`（その記録と、1つ前の記録は残す。終了コードは 0。古さだけで止まったときは、書かない：3.6の「メンテナンスコマンド」）。同期に失敗した後の印があれば、マシンを再起動する前は断り、再起動した後は、印を消して、標準エラーに1行書く（下記）。
- `gc`：いまの世代でないセグメントと、状態が持たないオブジェクトのファイルと、一時ファイルを消す（原本は消さない。6.12の125）。成功したら、`collected garbage in DATA: N segments, N object files, N temporary files`。同期に失敗した後の印があれば、マシンを再起動する前は断り、再起動した後は、印を消して、標準エラーに1行書く（下記）。
- `check`（案。#70 の計画への答え（2026-11-23）で決めた。3.6の「メンテナンスコマンド」の `check`）：データディレクトリの問題を探して、示し、何も変えない。使うのは、`whiteroom backup` のバックアップを、デーモンを動かす前に確かめるとき（下記の「`whiteroom backup`」の「戻す手順」）と、止めたデーモンのデータディレクトリを確かめるとき。見るのは、2つの領域：`engine`（エンジンのファイル。デーモンが開くときの復旧が変えるもの・使わないものと、ログとオブジェクトの問題の、すべて）と `original`（`files/` のすべての原本を、名前のハッシュと照らす）。見ないもの：表の行（インデックス・履歴・監査・アカウント）と、文書が指す原本の有無は、バックアップの上で、もう1つのデーモンを動かして、`whiteroom doctor`（下記）で確かめる。テーブルスキーマのバージョン（`meta` の `schema`）も、見ない：デーモンの知る版より新しい版のバックアップも、`check` は通し、起動を断るのは、`serve`（と、`compact`・`gc`・`accept-break`・`repair`）だけ（`check` の使い方の文にも、書いてある。範囲の残りは、6.12の288）。クラッシュで止まったデーモンのデータディレクトリは、デーモンの `Open` が直すもの（書きかけの末尾・`head` のずれ）を持つので、`check` は、問題として示す（直す前に示す）：デーモンを1度動かして、閉じると、通る。世代のセグメント1の見出しが、読まない版（新しすぎるものも、古すぎるものも）なら、その1つの問題で、`check` は止まる（`engine: <ファイル>: format version 1, older than this program reads (2 and 3)`。位置は付かない）（案。#145 のレビューの後）。セグメント1より古い版の、オブジェクトのファイルは、問題として示す（`engine: <ファイル>: format version 1, older than the first segment of its generation (2): a repair writes it again`）（案。#145 の測りの後）：`whiteroom-db repair -apply -keep DIR` が、書き直す。ほかの、前の版のファイルは、問題にしない：前の版のファイルが残っているかは、`check` では分からない（6.12の131）。
  - 出力：問題を、1行ずつ、標準出力に、領域で始めて示す（`engine: <ファイル> at offset N: <理由>`・`original: files/<2桁>/<ハッシュ>: <理由>`。位置が無いときは、`engine: <ファイル>: <理由>`）。キーも値も、オブジェクトと原本のデータも、出ない。最後に、まとめの1行：`no problems found in DATA`（0）、`N problems found in DATA`（1。1件なら `1 problem found in DATA`）、1000件で止めたときは `stopped after 1000 problems in DATA`（1）。確かめを動かせなかったとき（開いているプロセスがある・同期に失敗した後の印・マシンのブート IDを読めない・`DATA` がデータディレクトリでない・中断）は、標準エラーに `whiteroom-db check: <理由>` を示し、まとめの行は示さず、1で終わる（デーモンが開いているときは、約2秒待って、何も変えずに、`whiteroom-db check: data: the data directory is in use; stop whiteroom-db serve on it first`）。
  - 何も変えない：書けないデータディレクトリ（ディレクトリが0500、ファイルが0400でも）でも動く。エンジンのファイルにも、`files/` にも、書く呼び出しを、1つも使わない。デーモンが残した、`files/` の一時ファイルも、前の起動で同期に失敗したときの停止マーカー（`<DATA>/stopped`）も、そのまま残す（`serve`・`compact`・`gc`・`accept-break`・`repair -apply` は、停止マーカーを消す）。同じブート時の停止マーカーと、読めない停止マーカーは、`compact`・`gc` と同じ文で断る。
  - バックアップが示すもの：書きかけの末尾（`a torn tail, which Open would cut off`）と、`head` が、ログの終わりを指さないこと（`head names sequence 5, but the log ends with sequence 4`）は、チェックポイントが、バックアップの最後のレコードより前にあるか、無いバックアップで、2行並ぶ。チェックポイントが、最後のレコードまで届いているバックアップは、最後のレコードが切れると、チェックポイントが、ログと組にならず、1行になる（`engine: <DATA>/logdb/checkpoint: the log does not have sequence 5 at <DATA>/logdb/log/0000000000000001-0000000000000001.log offset 130248`）。どちらも、デーモンが開く前に示し、バックアップを変えない。例は、下記の「例」（3.5の「移行・バックアップ・リストアの条件」）。
- `accept-break`（案。#70 の計画への答え（2026-11-23）で決めた。3.6の「メンテナンスコマンド」の `accept-break`。7.4の「改ざんの検知」）：`-log LOG -record N` で指す、監査の記録の、ハッシュチェーンの断絶か、その前の、連番の欠落を、操作する人が調べた後に、認める（`LOG` は `login` か `activity`）。記録は、書き換えず、落とさず、足さない。デーモンを止めて、サーバーの上で動かす（ソケットには出さない：侵害された管理サーバーが、自分の書き換えを、認められないため）。`LOG` と `N` は、`whiteroom doctor` が示す問題の行（`audit log "login": record 7 (event 31): prev is not the hash of record 6`）の、ログと、記録の番号。切れ目とは、番号が、歩きが次に見るはずの番号（前の記録に1を足したもの。最初に読む記録は、1か、削除の後の K）で、`prev` が合わない記録：前の記録のハッシュでないもの、ハッシュチェーンの開始点の無いログで、記録1が `prev` を持つもの、K の `prev` が、ハッシュチェーンの開始点のハッシュでないもの（案。#147 の計画への答え（2026-11-25）で決めた）。飛びとは、番号が、それより先の記録（記録が無い所。`audit log "activity": record 4 (event 8): the number does not follow that of record 2`）と、ログの終わりで、頭が、最後の記録より先を指す所（`audit log "activity": the head in the table is record 6, but the last record is record 5 (event 11)`。`N` は、チェーンヘッドの連番）：認める（案。#147 の計画への答え（2026-11-25）で決めた）。修復が記す穴は、これとは別（下記の `repair`）。認める飛びは、歩きが次に見るはずの番号からでなく、そこから続く、欠落範囲の行と承認済みの連番欠落の行の後から、記録 N の1つ前（ログの終わりは、チェーンヘッドの連番）まで：`repair` の `gap:` の行が言う範囲と同じ。行が、ちょうど N の1つ前（チェーンヘッドの連番）で終わって、N（頭）を通さないときは、その行を、もう1度認める（飛びの行は、置き換わり、2つ目のイベント 0x05 が足される。欠落範囲の行は、そのままで、飛びの行が、別のキーに足される）（案。#147 のレビューへの答え（2026-11-25）で決めた）。
  - 成功：標準出力に `accepted the break at record N of the audit log LOG in DATA; whiteroom doctor checks the log again from it`（`DATA` は、フラグか設定ファイルの値のまま）、終了コードは 0、標準エラーには何も書かない（前のブート時の停止マーカーを消したときの1行は除く）。残る跡は、表 `chains` の行と、デーモンのイベント（0x03）と、その印。そのあと、`whiteroom doctor` は、その記録から、ハッシュチェーンを確かめ直し、切れ目を、問題でなく、告げる：`whiteroom doctor: note: audit log "login": the break at record 6 was accepted at 2026-11-24T02:42:10Z; the log is checked again from that record`（下記の「例」）。飛びを認めたときは、標準出力に `accepted the gap of the records A to B before record N of the audit log LOG in DATA; whiteroom doctor checks the log again from record N`（1件なら `the gap of record A`）、ログの終わりの飛びは `accepted the gap of the records A to B at the end of the audit log LOG in DATA; whiteroom doctor checks that the log ends with record M`（M は、最後に読んだ記録で、飛びの前に、欠落範囲の行か承認済みの連番欠落の行があっても、その行の最後の記録ではない。記録が1つも無いログイン履歴は `checks that the log has no record`、記録が1つも無いアクティビティログは `whiteroom doctor goes on reporting that the log has no record until the writer adds its next record`）を書き、跡は、表 `chains` の飛びの行と、イベント 0x05 と、その印。`whiteroom doctor` は、飛びを、問題でなく、告げる：`whiteroom doctor: note: audit log "LOG": record A is missing, and the gap was accepted at TIME; the log is checked again from record N`（複数なら `the records A to B are missing`。ログの終わりは `; the log ends with record M`。TIME は、UTC、RFC 3339）。記録が、認めた後に書き換わると、認めたことにならず、`doctor` は、問題を示す（もう1度認められる）。
  - 断る：標準エラーに `whiteroom-db accept-break: <文>`、終了コード1、何も変えない。ハッシュチェーンの行が読めない、ハッシュチェーンの開始点より前の記録（`record N of the audit log LOG is not in the store: the records before record K were deleted`）、記録が無い（`record N of the audit log LOG is not in the store`。飛びの中の記録は、`…: it is in the gap of record A before record M; accept the gap with -record M`）、同じ番号の記録が2つ以上ある、修復が記した穴の次の記録（`record N comes after the records A to B that whiteroom-db repair dropped: there is no break to accept`。1つの記録の穴は、`the record A`）、承認済みの連番欠落の次の記録（`record N comes after the records A to B whose gap is accepted already`。1つの記録の飛びは、`the record A`。行が続くときは、続く行を、すべて言う：`record N comes after the record 3 and the record 4 that whiteroom-db repair dropped: there is no break to accept`）、番号が、前の記録より小さい記録（`record N does not follow record M in number: it is below that record, which is neither a break nor a gap that can be accepted`）、飛びで、記録の `prev` が、ハッシュの形式でない（`record N does not follow record M in number, and its prev is not the hash of a record (sha256: and 64 lower case hexadecimal digits), so the gap before it cannot be accepted`）、飛びが、行にかぶさる（`the gap of the records A to B before record N would lie over ROW: no gap is accepted over a row that is there`。ログの終わりの飛びは、`the gap of … at the end of the audit log LOG would lie over ROW: …`。ROW は、`the hole of the records C to D`・`the accepted gap of record C` など）、K をまたぐ飛びで、K-1 のハッシュが、ハッシュチェーンの開始点のものでない（`record N comes after records before it that an earlier deletion left, the last of which, record K-1, does not have the hash that the chain start has of it: the gap before record N is not accepted`・`the gap of REC before record N is not accepted: record N does not have as its prev the hash that the chain start has of record K-1`・`the gap of REC before record N is not accepted: ROW does not have the hash that the chain start has of record K-1`。ログの終わりの飛びは、`the gap at the end of the audit log LOG …`）（この2つは、案。#147 のレビューへの答え（2026-11-25）で決めた）、切れ目の無い、最初に読む記録（`record 1 has no prev, as the first record of a log has none: there is no break to accept`・`record K has as its prev the hash that the chain start has of record K-1: there is no break to accept`）、K より前の記録が、まだある K（`record K comes after records before it that an earlier deletion left, which are still in the store: whiteroom-db compact drops them if they are what the deletion left; accept the break at record K then`）、前の記録に続く記録（`record N follows record N-1: there is no break to accept`）、認めてある（`the break at record N of the audit log LOG is already accepted`）、テーブルスキーマのバージョンが古い（`the store has the table schema S, and the first writer that connects through whiteroom-db serve (whiteroom serve admin, for one) upgrades it to T: accept the break then`。飛びは `accept the gap then`）。文と順は、3.6の「メンテナンスコマンド」（案。#147 の計画への答え（2026-11-25）で決めた）。記録として読めないイベントは、認められず、`whiteroom doctor` が、問題として示し続ける。修復（`whiteroom-db repair`）が、自分で作る穴は、記し、`whiteroom doctor` は、告げる（下記の `repair`）。修復の前からある飛びは、ここで認める。同じ番号の記録と、読めないハッシュチェーンの行と、前の削除の残りで合わないものと、記せない穴と、行にかぶさる飛びと、K より前で終わる、ログの終わりの飛び（頭が K-1 で、行の無い飛びも）は、認めず、直さず、問題のまま残す（7.4の「問題のまま残すもの」。6.12の289・290）。
  - 使い方の誤り（2）：`-log` が無い（`whiteroom-db accept-break: no audit log: give -log login or -log activity`）、`login` でも `activity` でもない、`-record` が無い（`…: no record: give -record N, the number that whiteroom doctor reports`）、1より小さい（`…: the records are numbered from 1, not 0`）、数でない。`-log` と `-record` は、フラグだけで、設定ファイルの項目は無い。データディレクトリを開いているプロセス・同期に失敗した後の印・書けないデータディレクトリは、`compact`・`gc` と同じ（下記）。
- `repair`（案。#144 の計画への答え（2026-11-25）で決めた。3.5の「メンテナンスモード」。3.6の「メンテナンスコマンド」の `repair`。7.4の「改ざんの検知」の「修復が記した穴」）：壊れたデータディレクトリを、バックアップから戻さずに、読めるものを残して、直す。使うのは、`whiteroom-db check` か `whiteroom doctor` が、エンジンの傷を示すとき、か、デーモンが開けないとき。直すのは、エンジンのファイル（`logdb/`）だけで、`files/` と、表の行は、変えない（修復の後に、落としたオブジェクトと、無い原本を、バックアップから復元するのは、`whiteroom recover`。下記）。デーモンを止めて、サーバーの上で動かす（ソケットには出さない）。
  - 動き方は2つ：`-apply` なしは、見るだけ：落とすものと、失うものを、行で示して、何も変えない（ファイルも、印も、バックアップも）。書けないデータディレクトリでも動き、前のブート時の停止マーカーは、消さずに、そのまま残し、同じブート時の停止マーカーは、断る（`check` と同じ）。`-apply -keep DIR` は、直す：先に、`logdb/` のバックアップを `DIR` に取り、それから、直す。
  - フラグ：`-config FILE`・`-data DIR`（ほかの保守と同じ）、`-apply`（直す）、`-keep DIR`（直す前の `logdb/` のバックアップの置き場所。`-apply` に必須）、`-truncate`（傷より後の、読めるコミットを、落とす）、`-drop-unreadable-records`（記録として読めないイベントを、落とす）。`-apply` と `-keep` は、一緒に書く：どちらか1つだけは、使い方の誤り（`whiteroom-db repair: no copy of logdb/: give -keep DIR, the directory for it, with -apply`・`whiteroom-db repair: -keep is for -apply: give -apply too, or leave out -keep`。使い方を示して、2で終わる）。`-truncate` と `-drop-unreadable-records` は、`-apply` なしにも書け、そのときは、`-apply` でするとおりの行を示す。使い方の文（`whiteroom-db repair -h`）が正で、この節は、その要点と、理由。
  - 落とすもの：読めないレコード（`drop: engine:`）と、データが読めないか、ハッシュが合わないオブジェクト（`drop: object`）と、ほかの世代のセグメントと、使わないファイル（`remove:`）。残る状態は、傷の前の、最後のコミットのものか、チェックポイントのもの：チェックポイントが覆う傷は、`-truncate` が要らない。傷より後に、読めるコミットがあるときは、それらを落とす（`lose:`）のは、`-truncate` のときだけ：書かなければ、`the commits A to B come after the damage at FILE offset N (REASON): repair with -truncate to drop them, or restore the store from a copy` で断り（1。何も変えず、バックアップも取らない）、選びを、操作する人に返す（1つなら `the commit A comes`）。傷が、ログの末尾で、その後に、読めるコミットが無いときは、`-truncate` は、要らない。切り詰めの後は、落としたコミットの、イベントの番号が、書き手の次のコミットから、また使われる（3.5の「メンテナンスモード」）ので、修復の前の「イベント N」と、後の「イベント N」は、別のイベントを指すことがある。
  - フォーマットバージョン（案。#145）：修復は、前の版のオブジェクトのファイルを、現在のバージョンに書き直す（コンパクションのように、世代のセグメント1の版では決めない）（案。#145 の測りの後）：プログラムが前の版を読むとき（版2から）だけで、版1では、`objects/` のファイルに、何も触れない（案。#145 のレビューの後）。セグメント1より古い版の、データがハッシュと合うオブジェクトのファイル（`check` と `whiteroom doctor` が示す。厳しい書き直しは、作らない。手で戻したものだけ）は、`recover:` の行（下記）に出て、直すものに数えるので、ほかに直すものが無くても、`-apply -keep DIR` が、バックアップを取り、書き直す（案。#145 のレビューの後）。`whiteroom-db compact` が、壊れた前の版のオブジェクトのファイルで失敗したときは、`repair -apply` が、そのファイルを、落としたオブジェクトとして落とし（`drop: object …`）、そのあとの `compact` が通る（案。#145 のレビューの後）。読まない版のファイルは、修復も、何も変えずに断る（`VersionError`）。
  - 記録として読めないイベント：デーモンのイベントでも、`audit.Decode` が読む記録でもないもの（書き手が、保存先の送らないものを送ると、残る。`whiteroom doctor` は、最初のもので、監査の確かめを止める）は、残して、番号を示し（`unreadable: event N`）、`-drop-unreadable-records` のときだけ、落とす（`; dropped`）。落としたイベントの後で、記録の番号が飛ぶときは、穴として記す。
  - 穴：記録を失うとき、修復が作る穴は、直した世代の中に、表 `chains` の行と、デーモンのイベント 0x04 で記す（`hole: …; recorded in the table chains`）：`whiteroom doctor` は、穴の後の記録から、ハッシュチェーンを確かめ直し、穴を、問題でなく、告げる（7.4の「修復が記した穴」）。修復の前から、あった飛びは、記さず、`gap: …` と示し、`whiteroom doctor` が、操作する人が `whiteroom-db accept-break` で認めるまで、問題として、示す（案。#147 の計画への答え（2026-11-25）で決めた）（承認済みの連番欠落は、記録済みとして、`gap:` に出ない）。`gap:` の行は、`accept-break` が認める飛びにだけ、コマンドを添える（認めない飛びと、`accept-break` は認めるが、認めても、書き手が足す、アクティビティログの次の記録まで、問題が続く、記録を1つも読んでいない、アクティビティログの終わりの飛びは、`whiteroom doctor goes on reporting it`）（案。#147 のレビューへの答え（2026-11-25）で決めた）。修復が、欠落範囲の行か承認済みの連番欠落の行を、すでに持つログで落とす記録は、その行の後（そこから続く行の最後の次）から数え、穴も、そこから記す（書き手が続けた欠落範囲の行は、広げず、次の行が、その後ろから始まる）。失った記録の数は、行の後から、記録の1つ前（ログの終わりは、チェーンヘッドの連番）までの範囲に、まるごと入る、すでにある欠落範囲の行と承認済みの連番欠落の行が持つ記録を除き（範囲に、まるごとは入らない行の記録は、除かない。その範囲の終わりで終わるのに、次の記録（頭）を通さない行の記録も、除かないが、その行が、そこから続く行の最後なら、下のとおり、穴を作らない）、落とすイベントが、残りに足りるとき、修復は、その範囲の、1つの穴を記し、中の行は、そのまま残す（案。#147 のレビューへの答え（2026-11-25）で決めた。7.4の「修復が記した穴」）。そこから続く行が、記録の1つ前まで届いて、その記録を通さないときは、穴を作らず、その行を、`gap:` に示し、コマンドを添える（`accept-break` が、もう1度認める）（案。#147 のレビューへの答え（2026-11-25）で決めた）。穴として記すのは、飛んだ記録の数以上のイベントを、その間で、修復が落とすときだけ（1つの記録は、1つのイベント）：それより少なければ、飛びの少なくとも一部は、修復の前から無かったので、飛びの全体を、`gap:` とする。ログの終わりも、同じ（頭が指す、最後に読んだ記録より後の記録の数と、残る状態の最後のイベントまでの間に、最後に読んだ記録より後で落とすイベントの数。切り詰めで落とすコミットのイベントは、数えない）。数は、ログごとに比べる。見分けの限り：落とすイベントが、飛んだ記録の数以上ある所に、たまたま、前からある飛びがあると、見分けられず、穴として記される。落とすイベントは、どのログのものか見分けないので、書き換えで消えた記録が、同じ範囲の別のログの傷のために、穴で覆われることもある（3.6の「メンテナンスコマンド」の `repair`）。穴の次の記録の `prev` が、ハッシュの形式でないときは、記せず、`hole: …; not recorded: …` と示し、`whiteroom doctor` が、問題として、示し続ける（問題のまま残すと決めたもの（案。#147 の計画への答え（2026-11-25）で決めた）。7.4の「問題のまま残すもの」）。テーブルスキーマのバージョンが8〜10の保存先は、穴を記すとき、同じ世代の中で、11にする（`schema: the table schema S is raised to 11, which has the rows of the holes`）。テーブルスキーマのバージョンが8より古い保存先は、穴を記すときだけ、断る（`<DATA>/logdb: the repair drops audit records, and the store has the table schema S, which has no table chains to record the holes in: a writer that opens the store (whiteroom-db serve) upgrades it to 11, or restore the store from a copy`）。保存先の外のチェーンヘッドは、落とした記録を指していれば、問題のまま（`-truncate` の後も）。
  - 直す前のファイル（`-keep DIR`）：`logdb/` の、すべてのファイルとディレクトリ（`lock/` も。読めない傷のあるファイルも）を、そのまま、`DIR/logdb/` に写す（ファイルは0600、ディレクトリは0700）。ファイルを同期し、続けて、ディレクトリを同期してから、直す。`DIR` は、無いか（親は、あること）、空のディレクトリで、`DIR` 自身が、シンボリックリンクでなく（断る。`DIR` の親のディレクトリは、シンボリックリンクでもよい）、データディレクトリでも、その中でもない（シンボリックリンクを解いて比べる）。誤り（`DIR: a symbolic link; -keep needs a missing or empty directory itself, not a link to one`・`DIR: not empty; -keep needs a missing or empty directory`・`DIR: not a directory; -keep needs a missing or empty directory`・`DIR: -keep is the data directory: the copy of logdb/ must be kept apart from it`・`DIR: -keep is in the data directory: …`・親が無いときは、システムのエラー）は、ロックを取る前にも断り、何も作らない。バックアップを取るときは、`DIR` を開き（無いときは、親を開いて、確かめた親と同じか比べ、`DIR` を作る）、開いたディレクトリが、確かめたものと同じか（デバイス番号と inode）を比べ、開いたディレクトリごしに、もう1度、空かを確かめる（確かめた後に、`DIR` が差し替わっても、ほかの場所に書かず、`DIR: changed while the repair opened it: run the repair again` で断る。無い `DIR` の親が差し替わったときは、親のパスで）。データディレクトリでも、その中でもないことは、開いたディレクトリで確かめる：開いたディレクトリ（`DIR` が無いときは、その親）から、`..` で、プロセスのルート（マウントの境目は越え、chroot のルートで止まる）まで上り、どれかが、データディレクトリ（デバイス番号と inode）なら、何も書かずに、`DIR: -keep is in the data directory: …` で断る（名前の確かめの後に、`DIR` の親のパスの途中のリンクが、差し替わっても、データディレクトリの中に、バックアップを作らない）。データディレクトリの中のディレクトリを、ほかの場所にバインドマウントしたものの下は、見分けない（3.6の「メンテナンスコマンド」）。上のディレクトリを調べられないときは、`DIR: cannot tell whether -keep is in the data directory: REASON` で断る。バックアップに失敗したときは、バックアップが作ったもの（`DIR` が無かったときは、`DIR` も）だけを消し、ほかは、消さない。`files/` は、写さず、変えない：バックアップ（`DIR/logdb/`）と、データディレクトリの `files/` が、直す前のデータディレクトリで、`whiteroom-db check` は、傷を、もう1度示す。バックアップは、パスワードのハッシュと、監査の記録を含むので、データディレクトリと同じに守る。何もすることが無い保存先（取り残された前の版のオブジェクトのファイルも、することに数える）は、`-apply` でも、バックアップを取らず、`DIR` を作らない。
  - 出力：標準出力に、1つずつ。キーも、値も、オブジェクトと原本のデータも、入らない（パスと、オブジェクトのハッシュと、番号は入る）。行は、次の順：

    | 行 | 意味 |
    | --- | --- |
    | `kept the files of DATA/logdb in DIR/logdb` | バックアップを取った（`-apply` のとき、最初の行） |
    | `drop: engine: FILE at offset N: REASON (sequence A to B, events C to D)` | 読めないレコード。カッコの中は、分かるものだけ（1つなら `sequence A`）。欠けたセグメントは、`at offset` が無い |
    | `drop: object HASH: FILE: REASON` | データが読めないか、ハッシュが合わないオブジェクト |
    | `lose: the commits A to B after FILE at offset N: REASON` | 傷より後の、読めるコミット（1つなら `the commit A`）。`-truncate` が無ければ、`; only with -truncate` が付く |
    | `recover: engine: FILE: REASON` | `Open` が、直すか、使わないもの（書きかけの末尾・`head`・チェックポイント・新しい世代）と、書き直すオブジェクトのファイル（セグメント1より古い版のもの）。`whiteroom-db check` と同じ文 |
    | `remove: FILE` | 消すファイル（ほかの世代のセグメント・一時ファイル） |
    | `unreadable: event N` | 記録として読めないイベント（`-drop-unreadable-records` のときは、`; dropped`）。1,000件を超えると、`unreadable: N more events` |
    | `hole: audit log "LOG": records A to B; recorded in the table chains` | 失う監査の記録の穴（1つなら `record A`）。記せないときは、`; not recorded: the record after it has no hash of the record before it that can be read` |
    | `schema: the table schema S is raised to 11, which has the rows of the holes` | テーブルスキーマのバージョンを、8〜10から11にする |
    | `gap: audit log "LOG": records A to B, which this repair does not make: whiteroom doctor reports it until it is accepted with whiteroom-db accept-break -log LOG -record N` | 修復が作らない、前からある飛び（飛んだ記録の数より、間で落とすイベントが少ない飛びも）。N は、飛びの次の記録（ログの終わりの飛びは、チェーンヘッドの連番）。A から B は、`accept-break` が書く飛びの範囲（欠落範囲の行か承認済みの連番欠落の行の後から。行が、N の1つ前で終わって、N を通さないときは、その行の範囲）。承認済みの連番欠落は、出ない |
    | `gap: audit log "LOG": records A to B, which this repair does not make: whiteroom doctor goes on reporting it` | 同じ飛びで、`accept-break` が認めないもの：前の削除が残した記録の間・K より前で終わる、ログの終わり・次の記録の `prev` が、ハッシュの形式でない・K をまたぐのに、K-1 のハッシュが、ハッシュチェーンの開始点のものでない・行にかぶさる。記録を1つも読んでいない、アクティビティログの終わりの飛びも（`accept-break` は認めるが、認めても、書き手が足す、アクティビティログの次の記録まで、問題が続く）。コマンドは、添えない |

    最後の行は、`nothing to repair in DATA`、`N things to repair in DATA; whiteroom-db repair -apply -keep DIR repairs them`（1件なら `1 thing to repair in DATA; … repairs it`。計画に切り詰めがあるときは `-truncate` を、`-drop-unreadable-records` を書いたときは、それを、コマンドに足して示す：`-truncate` は、書かなくても、切り詰めが要れば足し、書いても、切り詰めが要らなければ足さない）、`-apply` の後は、`repaired DATA: generation G, sequence S`。数える「もの」は、読めないレコードと、オブジェクトと、切り詰め（1つ）と、`recover:` と、`remove:` と、（`-drop-unreadable-records` のときの）落とすイベント。残す穴（`hole:`）と、前からの飛び（`gap:`）と、残す読めないイベントは、数えない：`unreadable:` や `gap:` の行の後に、`nothing to repair` が来ることがある。
  - 終了コード：見せたか、直したとき（直すものが無いときも）は 0。断ったか、失敗したときは 1（分かっている行を、先に標準出力に示し、`whiteroom-db repair: <理由>` を、標準エラーに）。使い方の誤りは 2。断るもの：切り詰めが要るのに、`-truncate` が無い（`-apply` のとき。見るだけの動きは、`lose:` の行に `; only with -truncate` と示して、0で終わる）、残るコミットが1つも無い（`<DATA>/logdb: no commit can be kept, so a repair would leave an empty store: restore the store from a copy`。見るだけの動きでも、行を示した後に、断る）、穴を記す必要があるのに、テーブルスキーマのバージョンが8より古い（上記）、状態を作れない（ベースを覆うチェックポイントの無い保存先：`FILE: corrupt at offset N: REASON; the base of generation G cannot be read, and no checkpoint has its state: restore the store from a copy`）、ハッシュチェーンの行が読めないログに、穴が要る（`audit log "LOG": <理由>: the repair cannot tell which of its holes are recorded`）、デーモンの知る版より新しいテーブルスキーマのバージョン（`<DATA>/logdb: the store schema is of version N, newer than this program knows (11)`）、`-keep` の誤り（上記）。データディレクトリを開いているプロセス・同期に失敗した後の印・書けないデータディレクトリ（`-apply` のとき）は、`compact`・`gc` と同じ（下記）。
  - 失敗と、2回目：直している間に、同期か、ベース終了レコードが失敗すると、`compact` と同じに、印を残す（バックアップは、取ってある）。ベース終了レコードの後の、チェックポイント・消すことの失敗は、印を残さず、保存先は、直った状態で、使わないファイルが残る：もう1度、`repair -apply -keep NEWDIR` を動かすと、`remove:` の行で、それを消し、行も、イベントも、足さない（バックアップは、前の `DIR` に残り、`NEWDIR` は、新しいもの）。`head` が、無かった保存先で、`head` を作ることの失敗も、印を残さないが、`head` を作るまで、`Open` は、直す前と同じに、`head: missing file` で断る（前の世代のセグメントと、前のチェックポイントも、残る）：もう1度、`repair -apply -keep NEWDIR` を動かすと、`recover:` の行（`head` と、前のチェックポイント）と、`remove:` の行（前の世代のセグメント）で、`head` を作り、それらを消し、行も、イベントも、足さない。傷んで、中のセグメントを欠く、完全でない新しい世代（修復もコンパクションも、自分では、そうは残さない）を、修復が消す途中で止まると、直す前の世代が、そのまま開くことがある（3.5の「失敗の扱い」）：もう1度、動かす。バックアップが失敗したときは、データディレクトリは、変わらない（バックアップは消される）。
  - 直した後：`whiteroom-db check` は、何も示さず、`whiteroom doctor` は、エンジンの傷と、修復が記した穴を、問題として示さない（穴は、標準エラーの、告げること）。示し続けるのは、修復が直さないもの：(1) 失ったオブジェクトと原本を指す、表の行（`index`・`history`・`original`。デーモンは、内容のモデルを知らず、`files/` は変えない）：`whiteroom recover` が、バックアップから復元する（下記。#149。6.12の291）。バックアップにもないものは、`whiteroom accept-loss`（下記）が認めるまで（#151。6.12の294）。(2) 監査ログのハッシュチェーンの問題：前からある飛びと、最初に読む記録の切れ目は、`whiteroom-db accept-break` が認めるまで（#147。6.12の289・290）。問題のまま残すと決めたもの（同じ番号の記録・読めないハッシュチェーンの行・前の削除の残りで合わないもの・記せない穴・行にかぶさる飛び・K より前で終わる、ログの終わりの飛び。7.4の「問題のまま残すもの」）と、読めないイベントと、記録を1つも残さないアクティビティログ（アクティビティログの次の記録まで）。(3) 保存先の外の頭が指す、落とした記録（6.12の293）。ベースを覆うチェックポイントの無い保存先は、断る（バックアップから復元する。6.12の292）。
  - 元に戻す（案）：直したものを捨てて、直す前に戻すには、デーモンを止めて、データディレクトリの `logdb/` を、別の名前に変え、バックアップの `DIR/logdb/` を、その場所に置く（モードを保つ：ディレクトリ0700・ファイル0600。持ち主は、デーモンのユーザー）。直した後に、デーモンが書いたものは、失う。この置き換えは、動かしていない（上記の「戻す手順」と同じ）。バックアップと `files/` を、1つのデータディレクトリにして、`whiteroom-db check` を動かすと、傷を、もう1度示すことは、確かめた（下記の「例」）。
  - 費用：直す前のバックアップの時間と、読みとコンパクションの時間は、データディレクトリの大きさに比例する。部品の測り（3.6の「メンテナンスコマンド」の `repair`。2026-11-24。修復そのものは、測っていない）：冷えたとき、確かめる読み（`check` の読み）とコンパクションは、352MiBで約1.2秒（0.48秒 + 0.74秒）、1,409MiBで約5.1秒（1.82秒 + 3.31秒）、2,817MiBで約12秒（4.57秒 + 7.46秒）で、ファイルごとの同期つきのバックアップは、0.88秒・3.38秒・21.97秒。メモリは、コンパクションが、2.8GiBで約5.3〜6.9GB。
- `compact` と `gc` と `accept-break` と `repair` は、デーモンを止めて、サーバーの上で動かす：履歴を消せる操作なので、ソケットには出さない（3.6の「メンテナンスコマンド」）。`check` と、`-apply` の無い `repair` も、デーモンが開いていないデータディレクトリにだけ動かす（保守と同じロックを取るので、動いている間、デーモンは、すぐには始まれず、`Backup` は失敗する）。データディレクトリを開いているプロセスがあれば、約2秒待って、何も変えずに、`whiteroom-db gc: data: the data directory is in use; stop whiteroom-db serve on it first`（`accept-break` なら `whiteroom-db accept-break: data: …`。`repair` なら `whiteroom-db repair: data: …`）で、1で終わる。待つ間も、保守が、エンジンのロックを持つので、動いているデーモンへの `whiteroom backup` は、その間、`whiteroom backup: the engine failed` で、1で終わる（2026-11-16に、動かして確かめた）。同期に失敗した後の印（3.6の「同期の失敗」）も、デーモンと同じに守る：マシンのブート IDを読めなければ、`whiteroom-db gc: cannot read the boot ID of the machine: …` で、マシンを再起動する前の印があれば、`whiteroom-db gc: data: a sync failed at …, and the machine has not restarted since; restart the machine before starting whiteroom-db on this directory again` で、何も変えずに、1で終わる。データディレクトリそのものに書けなければ、`whiteroom-db gc: data: whiteroom-db cannot write in the data directory (permission denied); it must be able to leave the mark of a failed sync there: give the directory to the user of the daemon` で、同じに、1で終わる（`-apply` の無い `repair` は、書かないので、書けなくても動く）。マシンを再起動した後の印は、エンジンを開いた後に消し、標準エラーに `whiteroom-db gc: data: a sync failed at … before the machine restarted; the mark data/stopped is removed: check the store with whiteroom doctor`（`accept-break` なら、行の初めが `whiteroom-db accept-break:`、`repair -apply` なら `whiteroom-db repair:`。`-apply` の無い `repair` は、`check` と同じに、前のブート時の停止マーカーを、消さず、1行も書かない）と書いて、続ける。保守の中で、エンジンが `ErrFailed` で失敗したときは、印を残す。
- どれも、データディレクトリを決めなければ、使い方の誤り（2）。

**リリースと配布**

案。#161 の計画への答え（2026-12-06）で決めた（6.12の126・302。作ったのは、`release/release.nix`・`.github/workflows/release.yml`・CIの `release` ジョブ）。

- 配るもの：リリースごとに、2つのアーカイブ `whiteroom-<VERSION>-linux-amd64.tar.gz`・`whiteroom-<VERSION>-linux-arm64.tar.gz` と、その2つのハッシュを並べた `SHA256SUMS`。GitHub のリリースに置き、タグは `v<VERSION>`。アーカイブは、同じ名前のディレクトリ1つで、中は `whiteroom`・`whiteroom-db`・`LICENSE`（Apache License 2.0）・`THIRD_PARTY_NOTICES` の4つだけ（ビルドの中で、一覧と照らす）。linux/amd64 と linux/arm64 だけ配る（デーモンは、Linuxだけで動く。6.12の283。darwin・windows の `whiteroom` は、配らない：6.12の308）。systemd のユニットと設定のファイルは、アーカイブに入れない（6.12の262）。
- 確かめ方（使う人）：アーカイブを置いたディレクトリで、`sha256sum -c SHA256SUMS --ignore-missing`（落としたものだけを確かめる）。来歴は、GitHub の artifact attestations（Sigstore。鍵は持たない）で、`gh attestation verify whiteroom-<VERSION>-linux-amd64.tar.gz -R WhiteRoomLab/whiteroom --signer-workflow WhiteRoomLab/whiteroom/.github/workflows/release.yml --source-ref refs/tags/v<VERSION>`（`SHA256SUMS` も同じ）：そのアーカイブを、`release.yml` の実行が、そのタグから作ったことを、署名で結ぶ（`--signer-workflow` と `--source-ref` を付けないと、このリポジトリの、ほかのワークフローの、ほかの ref の来歴も通る）。
- 静的なリンク：2つとも、動的なローダーも、共有ライブラリも要らない（`PT_INTERP` を持たないことと、動的なセクションが無いことを、ビルドの中で確かめる）。`whiteroom-db` は、コアを入れ（タグ `whiteroom_core`）、nixpkgs の `pkgsMusl` の cc（musl）で、`-trimpath -tags 'whiteroom_core osusergo netgo' -ldflags '-linkmode external -extldflags "-static -Wl,-z,stack-size=8388608"'` でリンクする。musl の、スレッドのスタックの既定は、128KiB（glibc は、ふつう8MiB）で、Goの runtime/cgo は、Linux では libc の既定のまま、スレッドを作るので、コアは、128KiBのスタックで呼ばれる。`-z stack-size` が、`PT_GNU_STACK` の memsz を8MiBにし、musl は、これを、静的な実行ファイルの、スレッドのスタックの既定にする（ビルドの中で、`readelf -lW` の `GNU_STACK` の memsz が `0x800000` であることを確かめる）。musl のほかに、GCC の起動のファイル（crt）と libgcc の断片が、静的に入る。`osusergo` なので、`-writer-user`・`-writer-group`・`-reader-group` の名前は、`/etc/passwd` と `/etc/group` だけから引く：LDAP などの、ほかの手段のユーザーとグループは、数で渡す。`whiteroom` は、cgoなし（`CGO_ENABLED=0`）で、名前解決は、Goの実装になる。
- 版：`whiteroom version`・`whiteroom-db version`（上記の表）が、`release/VERSION` の1行（`v` なし）と、ビルドしたコミットを示す。木に未コミットの変更があれば、コミットは `<rev>-dirty` で、CIのビルドとは、バイトが違う。同じマシンでは、同じ入力から、同じバイトを作る（`nix build .#whiteroom-db .#whiteroom .#release --rebuild` で確かめる：`.#release` だけでは、ストアに残る2つの実行ファイルは、作り直されない。アーカイブは、名前の順・コミットの時刻・所有者0・`gzip -n`）。別のマシンで、同じバイトになるかは、確かめていない。
- ライセンスの表示：`THIRD_PARTY_NOTICES` は、実行ファイルに入る、ほかの作品ごとに、1つの節（名前の行を、`=` の行ではさむ）と、どの実行ファイルに入るかを書き、ライセンスの全文を付ける：Go（標準ライブラリとランタイム。BSD-3-Clause。2つとも）、Unicode の表（`internal/nfc`。Unicode License v3。`whiteroom`）、HTML Standard の文字参照の表（`internal/html`。CC BY 4.0。`whiteroom`）、musl（MIT。`whiteroom-db`）、GCC Runtime Library Exception（crt と libgcc。`whiteroom-db`）。`whiteroom` には、Go が持つ IANA のタイムゾーンのデータ（`time/tzdata`。パブリックドメイン）も入り、Go の節が、これを書く。全文は、ビルドに使った版のソース（Go・musl・GCC）と、リポジトリのファイルから写す。節の1つでも欠けるか、本文が空か、その節の決まった文（sentinel）を持たなければ、ビルドが失敗する（節ごとに、本文を足す前に確かめる）。実行ファイルに入る作品を足したら、`release/release.nix` の `sections` と `requiredNotices` に節を足す。
- ソースからのビルド：動かすアーキテクチャーのマシンで、Nix で作る：`nix build .#release`（アーカイブ。`result/` の中に1つ）、`nix build .#whiteroom-db .#whiteroom`（実行ファイルだけ）、`nix build .#release-smoke`（アーカイブの実行ファイルをスモークテスト：`whiteroom-db init`、`serve`、サンプルサイトの `whiteroom init`、2つの `version`、SIGTERM で止める、`whiteroom-db check`。起動メッセージが `; engine: core)` で終わることも確かめる。待つコマンドは `timeout` で包み、失敗したら、デーモンの `serve.err` と `serve.out` を、標準エラーに出す）。Nix を使わずに作るなら、GNAT と cgo のCコンパイラーを自分で用意して、上記の「ビルド」の2つのコマンドにする（glibcに動的にリンクする、手元で動かすためのもの）。静的なビルドの形は、`release/release.nix` が決める。クロスビルドはしない：`build.sh` が、`GOARCH` がホストと違えば断り、クロスの GNAT（`pkgsCross.aarch64-multiplatform` の gnat15・gprbuild）は、`flake.lock` の nixpkgs では、キャッシュに無い。
- リリースの手順：(1) `release/VERSION` を、新しい版に上げて、`main` に入れる。(2) そのコミットに、`v<VERSION>` のタグを付けて、push する。(3) `.github/workflows/release.yml` が動く：タグが `v` と `release/VERSION` の行を足したものと同じかを確かめ（違えば失敗）、タグのコミットが `origin/main` の祖先であることを確かめ（`main` に入っていないコミットのタグからは、公開しない）、2つのランナー（`ubuntu-24.04`・`ubuntu-24.04-arm`）で、`nix build -L .#release .#release-smoke` を動かし、受け取ったアーカイブが、このタグの2つ（`whiteroom-<VERSION>-linux-amd64.tar.gz`・`whiteroom-<VERSION>-linux-arm64.tar.gz`）だけであることを確かめ、`SHA256SUMS` と attestation を作って、下書きのリリース（draft）に、2つのアーカイブと `SHA256SUMS` を置く。(4) 下書きの中身を確かめ、手で公開する。`v*` のタグを作る・動かす・消すことは、リポジトリの ruleset `release tags`（GitHub の設定。2026-12-06 に作った）が、リポジトリの管理者の役割だけに絞る（`GITHUB_TOKEN` も、`v*` のタグを作れない）。権限は、ワークフローの既定が `contents: read` で、公開のジョブだけに `contents: write`・`id-token: write`・`attestations: write` を与える。使う秘密は、`GITHUB_TOKEN` だけ。`release.yml` の action は、タグでなく、コミットの SHA で固定する（公開するワークフローで、タグが動かされても、同じコードが動くため。`ci.yml` は、タグのまま）。2つのジョブには、`timeout-minutes: 30` を置く。PR と `main` の CI は、`release` ジョブが、同じビルドと試しを、2つのアーキテクチャーで、公開せずに動かす（アーカイブは7日だけ置く）。
- 確かめていないこと：タグの push で動く `release.yml` の全体（タグと `release/VERSION` の照らし・attestation・下書きのリリースの作成は、まだ動かしていない）。CIの `release` ジョブは、ビルドと試しを、2つのアーキテクチャーで動かし、通った（3.6の「計測結果」）。

**`whiteroom init`**

```text
whiteroom init [-config FILE] [-db DIR] -login LOGIN -name NAME -email ADDRESS [-theme DIR] [-url URL] [SITE]
```

動いているデーモン（ソケットディレクトリ `DIR`）の、できたての保存先（`whiteroom-db init` が作ったデータディレクトリ。3.6の「実行ファイル」）に、最初のコミットと、最初の管理者のアカウント（7.3の「作る」）を入れ、`SITE` があれば、そのサイトの文書とメディアを取り込む（6.7の「インポート（案）」）。データディレクトリは、作らない（開けない。`whiteroom-db init` が作る）。

| 引数・フラグ | 内容 | 省略したとき |
| --- | --- | --- |
| `SITE` | 取り込むサイトのディレクトリ（4.3の「サイトのディレクトリ」） | 取り込まない（設定ファイルの `site` は、取り込まない） |
| `-config FILE` | 設定ファイル（上記。`db`・`theme`・`url` を使う） | 読まない |
| `-db DIR` | 繋ぐデーモンのソケットディレクトリ。書き手として繋ぐ | 設定ファイルの `db`（無ければ、使い方の誤り） |
| `-login LOGIN`・`-name NAME`・`-email ADDRESS` | 最初の管理者のログイン名・表示名・メールアドレス（7.3） | 必須（空の値は、書かないのと同じ） |
| `-theme DIR` | `SITE/theme` の代わりのテーマ。`SITE` の検証だけに使う | 設定ファイルの `theme`、無ければ `SITE/theme`（`SITE` を書いたときだけ） |
| `-url URL` | `SITE` を、サイト設定の `url` が `URL` のものとして検証する（上記の「環境ごとの `url`」）。保存する設定は、書かれた `url` のまま | 設定ファイルの `url`（`SITE` を書いたときだけ） |

規則（保存先を新しいものに限ること・試しのインポート・失敗のあとの扱いは、案）：

- 作るもの：保存先の最初のコミット（まだ無ければ。テーブルスキーマのバージョン・`store.create` の記録。3.4・7.4）と、ロールが admin の最初の管理者（パスワードつき。`account.CreateFirst`）。`SITE` があれば、その文書とメディアの原本を、最初の管理者が取り込んだものとして保存する（`edit.ImportWith`。設定の文書も）。作るのは、これだけ：既定のテーマも、スキーマファイルとテーマの雛形も作らない（6.12の69）。`SITE` を書かなかった保存先は、設定の文書が無いので、管理 API で最初の設定を保存する（`PUT /api/settings`。9.7）まで、サイトをビルドできない。
- 新しい保存先だけ：保存先に、アカウントも、文書（設定・エントリー・ターム・メディア・著者・メニュー・フォーム・リダイレクト）も、あってはならない。あれば、何も変えずに、`whiteroom init: the store of DB has accounts: init is for a new store`（文書なら `has documents`）で、1で終わる。管理者を作る前に失敗した、前の `whiteroom init` が残した保存先（コミットはあり、アカウントも文書も無い）は、使える。テーブルスキーマのバージョンが1〜6の保存先は、開くときに、テーブルスキーマのバージョンを上げる（1回のコミット。3.4の「テーブルスキーマのバージョン」）ので、そのコミットだけは、断る前に書かれる。
- 確かめる順（先に確かめるのは、聞いても使えないパスワードを、聞かないため）：(1) フラグと引数（`-login`・`-name`・`-email` のどれかが無い・空、引数が2つ以上、`SITE` の無い `-theme`・`-url`。2）、(2) 設定ファイル（2）、(3) ソケットディレクトリが決まること（2）と、`-url`（2）、(4) 保存先を開くこと（デーモンに2秒で届かない・デーモンが30秒答えない・書き手の接続が別のプロセスのもの・書き手として繋げないユーザー。1。コミットがまだ無ければ、ここで最初のコミットを作る）、(5) 保存先が新しいこと（1）、(6) `SITE` を開くこと（スキーマファイル・サイト設定・テーマ。1）、(7) `SITE` の試しのインポート（下記。1）、(8) パスワードを読む（上記の「パスワードの入力」）、(9) 管理者を作る、(10) `SITE` を取り込む。ログイン名・表示名・メールアドレスとパスワードの問題は、管理者を作るときに分かるので、パスワードを読んだ後に、1行ずつ示す（`whiteroom init: -email: …`・`whiteroom init: the password: …`。端末では、パスワードの問題だけのときに、聞き直す。6.12の263）。
- 試しのインポート：`SITE` は、パスワードを聞く前に、試しのインポート（保存先に、文書も、記録も保存しない）で確かめる。インポートを断る問題は、試しの問題で、標準エラーに、ビルドの警告と同じ形で示して（ファイルは、作業ディレクトリからのパス）、`init` は、そこで止まる。試しが置いた原本は、デーモンに残る（どの文書も指さない原本。あとの本インポートが使う。`whiteroom-db gc` は、原本を消さない。6.12の125）。インポートの警告は、本インポートのときに、標準エラーに出る。
- 標準出力：成功したら、`initialized the store of DB`・`created the administrator LOGIN (ID)`、`SITE` があれば、`imported the site SITE`。`DB` は、フラグか設定ファイルのソケットディレクトリ。標準エラー：インポートの警告（ビルドの警告と同じ形。ファイルは、作業ディレクトリからのパス）。
- 失敗したとき：`init` は、ファイルを消さない（データディレクトリを知らず、開かない）。管理者を作る前の失敗（保存先が新しくない・サイトの問題・パスワードを読めない・取り消し）は、保存先に、最初のコミット（と、試しが置いた原本）のほかは、書かない。直して、もう一度 `whiteroom init` を動かせば、その保存先を使う。管理者を作った後の失敗（インポートの問題・取り消し・書き込みの失敗）は、保存先に、管理者があって、サイトが無い（デーモンが、止まったときに届いていたインポートのコミットを、保存したことを除く）。標準エラーに、その保存先の名前と管理者のログイン名を言って、やり直す手順を示す（`whiteroom init: the store of DB now has the administrator LOGIN, and no site, unless the daemon stored the import as the command stopped; to start over, stop whiteroom-db, remove its data directory, make it again with whiteroom-db init, start it, and run whiteroom init again`）。やり直すには、デーモンを止め、データディレクトリを手で消し、`whiteroom-db init` で作り直して、デーモンを動かし、もう一度 `whiteroom init`（6.12の263）。強制終了（SIGKILL・2回目のCtrl-C・電源の断）の後も、保存先は、どちらかのとおり。
- 記録：保存先を作る `store.create`（`system`）、管理者を作る `account.createFirst`（`system`）、取り込む `site.import`（最初の管理者）（7.4）。
- 秘密：パスワードは、標準入力だけ。`-login`・`-name`・`-email` は、引数なので、`ps` に見える（秘密ではないが、個人情報）。

**`whiteroom serve admin`**

```text
whiteroom serve admin [-config FILE] [-db DIR] [-addr ADDR | -socket PATH] [-origin URL] [-trusted-proxy PREFIX]... [-tmp DIR] [-out DIR] [-cache DIR] [-theme DIR] [-workers N] [-memory MiB] [-url URL] [SITE]
```

デーモン（ソケットディレクトリ `DIR`）に、書き手として繋ぎ（接続は1つ。読むための接続は、読み手用のソケットに、要るだけ。3.6の「接続」）、管理サーバー（9.6）と管理 API（9.7）を、止めるまで動かす。データディレクトリは開かず（開くのはデーモンだけ）、チェーンヘッドも書き出さない（デーモンが、自分の標準エラーに書く。3.6の「チェーンヘッドの出力」）。サイトは、起動のときと、公開に結びつく変更の後に、保存先からビルドして、出力先に公開する（`Publisher`。4.4）。`SITE` からは、スキーマファイルとテーマだけを読む。コマンドは `internal/admin` を変えず、`-origin` と `-trusted-proxy` と `-tmp` から、その設定（`Origin`・`TrustedProxies`・`TempDir`。9.6）を作る。

| 引数・フラグ | 内容 | 省略したとき |
| --- | --- | --- |
| `SITE` | スキーマファイルとテーマのディレクトリ | 設定ファイルの `site`、無ければ `.` |
| `-config FILE` | 設定ファイル（上記） | 読まない |
| `-db DIR` | 繋ぐデーモンのソケットディレクトリ | 設定ファイルの `db`（必須） |
| `-tmp DIR` | 管理 API の、一時ファイルのディレクトリ（下記）。このサーバーだけが使う | 設定ファイルの `tmp`、無ければ `SITE/tmp` |
| `-addr ADDR` | 待ち受けるloopbackのTCPのアドレス（`IPアドレス:ポート`）。`-socket` とは、どちらか1つ | 設定ファイルの `addr`、無ければ `127.0.0.1:8081` |
| `-socket PATH` | TCPの代わりに、待ち受けるUnixドメインソケットのパス。`-origin` が要る | 設定ファイルの `socket` |
| `-origin URL` | ブラウザーが管理サーバーを開くオリジン（9.6） | 設定ファイルの `origin`。無ければ、TCPのときだけ、`http://` と待ち受けたアドレス |
| `-trusted-proxy PREFIX` | `X-Forwarded-For` を信じるリバースプロキシのアドレス（IPアドレスか、CIDRの範囲。繰り返せる） | 設定ファイルの `trustedProxies`、無ければ無し |
| `-out DIR`・`-cache DIR`・`-theme DIR`・`-workers N`・`-memory MiB`・`-url URL` | `whiteroom build` と同じ（上記） | 同じ |

規則：

- 待ち受け：loopbackのTCP（`-addr`）か、Unixドメインソケット（`-socket`）の、どちらか1つ（1つのプロセスは、両方では待ち受けない。6.12の254）。サーバーは、TLSを終えない（9.6）。
  - TCP：`IPアドレス:ポート` で、アドレスは `127.0.0.0/8` か `[::1]` だけ。ホストの名前（`localhost` も。別のアドレスに解決されることがあるため）、空のホスト（`:8081`）、loopbackでないアドレス（`0.0.0.0`・`192.0.2.1`）は、2で断る（`whiteroom serve admin: -addr "0.0.0.0:8081" is not a loopback IP address and a port, such as 127.0.0.1:8081 or [::1]:8081`）。平文のhttpを、ネットワークに出さないため。ポートの `0` は、OSが選ぶ。
  - ソケット：ファイルを、モード0660で作り（作った後に `chmod` する。6.12の254）、止めるときに消す。パスは、Linuxで107バイトまで（長いと、パスにあるものを見る前に、断る：`listen unix PATH: the path of a socket has at most 107 bytes, and this one has 108`）。`@` で始まるパスは断る（Linuxでは、ファイルの無い抽象ソケットになるため。ファイルの名前が `@` で始まるときは、`./` を付ける。設定ファイルの `socket` も同じで、`@` で始まる値は、そのファイルのディレクトリを付けずに、断る）。パスにソケットでないものがあれば、そのまま残して、1で断る。ソケットファイルがあれば、繋いでみて、繋がれば断り（動いているサーバーがある）、`connection refused` なら、止まったプロセスが残した古いものとして、消して作る（ほかのエラーは断る）。`-socket ""` は使い方の誤り。
  - 決め方：`-addr` と `-socket` の両方を書くのは、使い方の誤り（2）。どちらかを書けば、そのほうだけで決まり、設定ファイルの `addr` と `socket` は見ない。どちらも書かず、設定ファイルに両方あるのは、設定ファイルの誤り（2）。どこにも無ければ、`127.0.0.1:8081`。
- オリジン：`-origin`、設定ファイルの `origin`、TCPのときだけ `http://` と実際に待ち受けたアドレス（既定なら `http://127.0.0.1:8081`）、の順。ソケットには、オリジンを作れるアドレスが無いので、書かないと、2で終わる。リバースプロキシの背後では、TCPでも、公開する `https` のオリジンを書く。オリジンと待ち受けが合うかは、確かめない。オリジンの形（`https`か、localhostのhttp。9.6）は、起動のときに `internal/admin` が確かめ、断れば1で終わる（`whiteroom serve admin: admin: invalid origin "http://example.com": use https, or http on localhost`）。
- 信頼するプロキシ：`-trusted-proxy` は省ける。ソケットから来た接続は、いつも、信頼するプロキシとして扱う（9.6）ので、ソケットのときに書くのは、`X-Forwarded-For` の中の、その先のプロキシだけ。TCPで、リバースプロキシの背後なら、そのプロキシのアドレス（同じマシンなら `127.0.0.1`）を書く。書かないと、すべてのクライアントが、プロキシの1つのアドレスとして数えられ、試行の制限とログイン履歴が、クライアントを区別できない（9.6の「設定の責務」）。コマンドは、待ち受けから、信頼するプロキシを足さない。フラグを書くと、設定ファイルの並びは使わない。すべてのアドレスを含む範囲（`0.0.0.0/0`）は、2で断る。
- 警告：オリジンが `https` で、待ち受けがTCPで、信頼するプロキシが1つも無いと、起動のときに、標準エラーに1行示す（`whiteroom serve admin: warning: the origin is https, but no trusted proxy is given: behind a reverse proxy every client counts as the proxy; give its address with -trusted-proxy, or trustedProxies in the config file`）。ソケットのときは、示さない。
- 一時ファイル（案。6.12の270）：管理 API は、メモリに乗らない本文と答え（256KiBを超えるもの）を、`-tmp` のディレクトリの一時ファイル（`.tmp-` と16進数16桁。モード0600）に置く（9.7の「上限」）：アップロードは、全部受け取ってから、保存先に渡し、原本の取得は、保存先から、先にこのディレクトリへ写してから、送る（遅いクライアントが、デーモンへの接続を持ち続けないため）。デーモンの `files/` には置かない（3.6の「原本」）。ディレクトリは、このサーバーだけが使う、管理用のユーザーだけが読み書きするディスクのもの（ほかのサーバーが同じディレクトリを使うと、起動のときに、その一時ファイルを消す）。無ければ、モード0700で作る（親は作らない：`whiteroom serve admin: mkdir DIR: no such file or directory`）。あるものは、モードを変えない（ディレクトリでなければ、`whiteroom serve admin: DIR: not a directory`）。起動のとき、前のプロセスが残した一時ファイルを消す（名前が `.tmp-` と小文字の16進数16桁のふつうのファイルだけ。ほかのファイルとディレクトリは、消さない）。止めても、ディレクトリは残る。既定の `SITE/tmp` は、サイトのディレクトリの読み込みも、ビルドも、画像のキャッシュの掃除も、見ない。`SITE` をGitで管理するなら、`tmp/` は、`out/`・`cache/` と同じく、無視するものになる。
- 起動の順（失敗したら、そこで止め、開いたものを閉じて、1で終わる。フラグと設定ファイルの誤りは2）：フラグと設定ファイル → `SITE` のスキーマファイルとテーマ → デーモン（書き手として繋ぐ。届かなければ、2秒待って、`whiteroom serve admin: DIR: cannot reach the daemon: dial unix DIR/writer.sock: connect: no such file or directory` で失敗する。書き手のロックか、書き手の接続が、別のプロセスのものなら（ほかのサーバーか、`whiteroom init`・`account`・`recover`・`accept-loss -apply` が動いていれば。デーモンが止まっていても）、同じ2秒の後、`whiteroom serve admin: DIR: another process is connected as the writer`。書き手のユーザーでなければ、すぐに `whiteroom serve admin: the user 1000 is not the writer of this daemon`。デーモンが、接続を受けて、30秒、何も答えなければ、`whiteroom serve admin: DIR: cannot reach the daemon: the daemon has sent nothing for 30s`）→ 一時ファイルのディレクトリ → 待ち受け → アカウント → `Publisher` → サーバー。デーモンが先に動いていること（下記の「設定の例」の起動の順）。
- 起動メッセージ：待ち受けを始めたら、標準出力に1行（`serving admin of the store of DB at ORIGIN (listening on ADDR)`。ソケットは `(listening on socket PATH)`）。`DB` は、フラグか設定ファイルの、ソケットディレクトリのまま。`ORIGIN` は、サーバーが `Origin` ヘッダーと比べる形（ブラウザーが送る形にそろえたもの。9.6）で、書いた値と違うことがある（`-origin HTTPS://Admin.Example.COM/` は `https://admin.example.com`、`-addr 127.0.0.1:80` だけなら `http://127.0.0.1`）。`curl` などの `Origin` には、この行のものを書く。`ADDR` は実際に待ち受けたアドレス（ポート `0` は、決まった番号）。`PATH` は、フラグか設定ファイルの値のまま（設定ファイルの相対パスは、そのファイルのディレクトリからのもの）。
- 起動のビルド：起動したら、保存先のいまの内容のビルドを始める（4.4）。ビルドの結果は、標準出力に書かない（管理 API の `GET /api/builds` で読む。9.7）。`whiteroom build -db` を、動いているサーバーの横で動かすときは、サーバーとは別の `-out` と `-cache` を渡す（6.12の104。下記の「保存先からの `whiteroom build`」）。
- 標準エラーに書くもの：(1) 上記の警告。(2) エラーのログ（日時つきの行）：サーバーのエラー、信頼しない相手の `X-Forwarded-For`（9.6の「記録」）、`the record of <操作> was not written: …`、`cannot record login.suppressed: …`、`closing the store: …`、デーモンに届かない・30秒、答えない（`the daemon of the store cannot be reached: …`。1分に1行まで。下記）。チェーンヘッドの行は、書かない（デーモンが書く。上記の「`whiteroom-db`」）。書けなくても（読む側の終わったパイプでも）、サーバーは止まらない（上記の「終了コード」）。
- デーモンが無い間：起動した後は、デーモンが止まっても、サーバーは止まらない。保存先を使う要求（ログインと、Cookieのあるセッションの確かめに、保存先を読むので、ログインを要する口のすべて。Cookieの無い要求は、保存先を読まずに、ふつうに401）は、デーモンに2秒届かなければ、503（`busy`。`Retry-After: 5`。9.6・9.7）で答え、ログに、1分に1行（`the daemon of the store cannot be reached: DIR: cannot reach the daemon: dial unix DIR/reader.sock: connect: no such file or directory`）。デーモンが、接続を受けて、30秒、答えなければ、期限が30秒より長い要求（アップロード・原本の取得・ログ。9.7）は、同じ503と、同じ行（`the daemon of the store cannot be reached: DIR: cannot reach the daemon: the daemon has sent nothing for 30s`）で終わる。期限が30秒の要求は、リクエストのタイムアウトが先に来て、503になる（行は無い。9.6）。ログの `Events` と、保存の `Commit` の答えも、デーモンの合図が30秒途切れれば、同じに切れる（ログの要求は、120秒の期限より先に、30秒で。保存は、期限が30秒の口なら、その期限が先。3.6の「接続」の「長時間リクエストの進捗通知」。9.7）。ログの `Events` は、自分の読みが返らなければ、デーモンの中のほかの要求が動いていても、合図が途切れて30秒で切れる（#138）。保存の `Commit` も、自分の書き込み（同期など）か、その `Commit` が待つ要求の呼び出しが返らなければ、デーモンの中のほかの要求が動いていても、合図が途切れて30秒で切れ、同じ503になる（期限が30秒の口では、その期限が先。3.6の「接続」の「長時間リクエストの進捗通知」。6.12の267。#140）。デーモンが戻れば、次の要求から、新しい接続で動く（サーバーの起動し直しは要らない。ログインしていたセッションは、そのまま使える。Cookieは、この503では消さない）。書き手の接続は、次の書き込みで張り直す（それまでの間は、別の書き手が繋げる。下記）。
- 実行ファイルの入れ替え（案。#136）：プロトコルの版が変わるリリース（版3は #136）では、`whiteroom-db` と `whiteroom` を、一緒に入れ替え、管理サーバーを、新しい実行ファイルで起動し直す（3.4の「エンジンと設定」・3.6の「プロトコル」の「版と互換」）。止める順は、下記の「止める」と「設定の例」のとおり（管理サーバーと書くコマンドを止めてから、デーモンを止め、2つの実行ファイルを置き換え、デーモン、管理サーバーの順に起動する）。動いている古い `whiteroom serve admin` のまま、`whiteroom-db` だけを入れ替えると、デーモンが動き直した後の、サーバーの繋ぎ直しの `Hello` が、デーモンの版の断り（`protocol version 2, but the daemon speaks version 3`）になる：`store.ErrUnavailable` ではないので、保存先を使う要求（ログインを含む）は、サーバーを起動し直すまで、500（`internal`）で答える（503 ではない。コードから導いたことで、動かしては確かめていない）。版の違う組で動かしたコマンドは、`Hello` の断りで、1で終わり、`whiteroom serve admin` は、起動しない。エンジンのフォーマットバージョンを上げるリリースでは、新しい `whiteroom-db` が、前の版のファイルを読み、書くのは、現在のバージョンだけで、初めて開いたとき（`Update` が無くても）、`head` を、現在のバージョンで書く：前のリリースは、それ以後、その保存先を、何も変えずに拒否するので、戻す道は、版を上げる前に取ったバックアップ（`whiteroom backup`）を戻すこと（下記の「戻す手順」）で、入れ替える前に、バックアップを取る（3.4の「エンジンと設定」）（案。#145 の計画への答え（2026-12-01）で決めた）。次の、フォーマットバージョンを上げるリリースを入れる前には、デーモンを止めて、`whiteroom-db compact` を動かす（コミットの無い保存先も）：動かさないと、次のリリースは、2つ前の版のファイルを、開くときに、何も変えずに拒否する。拒否されたときは、1つ前のリリースに入れ替えて、`compact` を動かす（案。#145 のレビューの後）。
- 止める：Ctrl-C（SIGINT）か SIGTERM で、次の順に止める：(1) HTTPのサーバー（待ち受けを閉じる。ソケットファイルも、ここで消える。処理中のリクエストが終わるのを10秒まで待つ。終わらないものは、接続を閉じる）、(2) `Publisher`（動いているビルドは、取り消す）、(3) 1分ごとの仕事（数えたログインの失敗を、最後に書く。5秒まで）、(4) デーモンへの接続を閉じる。0で終わる。2回目のシグナルでは、待たずに、すぐに終わる。HTTPのサーバーか `Publisher` が、自分で失敗したときも、同じ順に止めて（処理中のリクエストも、同じに待つ）、エラーを示し、1で終わる。強制終了（SIGKILL・電源の断）では、最後の1分の、数えたログインの失敗を失い、ソケットファイルが残る（次の起動が、古いものとして置き換える）。デーモンは、止めない：デーモンは、管理サーバーを止めた後で止める（下記の「設定の例」）。
- 同じデーモンに繋ぐ、2つ目のサーバーは、書き手のロックで失敗する（上記）。`whiteroom init`・`whiteroom account reset`・`account delete`・`whiteroom recover`・`whiteroom accept-loss -apply` も、書き手として繋ぐので、サーバーが動いている間は動かない。`whiteroom backup`・`doctor`・`build -db`・`accept-loss`（`-apply` なし）は、読み手なので、動いていてもよい。
- デーモンを動かし直した後、サーバーの次の書き込みまでは、サーバーの書き手の接続が無いが、サーバーが書き手のロックを持つので、その間も、2つ目のサーバーと `whiteroom init`・`account`・`recover`・`accept-loss -apply` は断られる（3.6の「接続」の「書き手のロック」。#126）。直す前は、その間に動かした書き手が繋がった：2つ目のサーバーは起動して動き、先のサーバーは、書き込み（ログインも）に、2秒ずつ待って、500で答えた（2026-11-16と17に、1つのUnixユーザーで確かめた。2026-11-17のログインは、4.1秒で500）。先のサーバーと同じ設定で動かした2つ目も、一時ファイルのディレクトリを触る前に、書き手のロックで失敗する。書き手のロックを取らないプログラムは、ロックでは止まらない（デーモンが入れる書き手は1つで、保存先は壊れない。残る取り違えは、3.6の「答えが来ないとき」）。
- 1分ごとの仕事：数えただけで、まだ書いていないログインの失敗（7.4の `login.suppressed`。6.12の235）を書く（`FlushSuppressed`）。止めるときにも、1回行う。
- 記録：書くプロセスとして、管理 API の操作（ログイン履歴とアクティビティログ。7.4）と、ビルドの結果を、保存先に足す。コマンド自身は、テーブルスキーマのバージョンが古い保存先に、書き手として繋いだときの更新の記録（`store.upgrade`。3.4）のほかは、足さない。
- 秘密：コマンドは、パスワードもトークンも扱わない（標準入力は読まない）。セッションのトークンは、管理 API の `Set-Cookie` だけで渡り、招待と再設定のトークンは、管理 API のレスポンスボディだけにある（9.6・9.7）。標準エラーに書くのは、チェーンヘッドではなく、日時つきのログだけ（上記）。

**保存先からの `whiteroom build`**

```text
whiteroom build -db DIR [-config FILE] [-out DIR] [-cache DIR] [-theme DIR] [-workers N] [-memory MiB] [-url URL] [SITE]
```

`-db DIR` か、設定ファイルの `db` を決めると、ビルドは、サイトのディレクトリでなく、デーモン（ソケットディレクトリ `DIR`）の保存先の文書と原本から作る（4.4の「スナップショット」）。`SITE` からは、スキーマファイルとテーマだけを読む。ほかは、サイトのディレクトリからのビルドと同じ（出力先・キャッシュ・`-theme`・`-workers`・`-memory`・`-url`、警告・エラー・結果の行、取り消し。上記）。

- 読み手として繋ぐ：読み手用のソケットに繋ぎ、保存先に何も書かず、記録（7.4）も足さない。予約の公開（4.4）もしない（書く操作のため）。動いている `whiteroom serve admin` が、同じデーモンに繋いでいてもよい。デーモンに届かなければ、2秒待って、`whiteroom build: DIR: cannot reach the daemon: dial unix DIR/reader.sock: connect: no such file or directory` で、1で終わる（出力先もキャッシュも、作らない）。デーモンが、接続を受けて、30秒、何も答えなければ、`whiteroom build: DIR: cannot reach the daemon: the daemon has sent nothing for 30s` で、1で終わる（同じく、何も作らない）。
- 動いているサーバーの横で：サーバーとは別の `-out` と `-cache` を渡す（画像のキャッシュのディレクトリは、同時に動く2つのビルドで共有できない。4.3の「画像のキャッシュ」。6.12の104）。サーバーと同じ出力先で、サーバーのビルドが動いていれば、`whiteroom build: another build is running in OUT` で、1で終わる。動いていなければ、同じ文書と同じ `url` から、同じ名前のリリースができ、`release … in OUT is already published` になる。
- 行の名前：保存先の文書は、名前（`menus/mnu_….json` など）のまま示し、`SITE` を前に付けない。スキーマファイルは `SITE/site/schema.yaml`、テーマは `-theme` か `SITE/theme` から。
- 設定の文書が無い保存先は、1で失敗する（`whiteroom build: the store of DB has no site settings: whiteroom init imports those of a site, and the admin API saves them (PUT /api/settings)`）。出力先もキャッシュも、作らない。
- 設定ファイルに `db` があると、`-config FILE` つきの `whiteroom build` は、デーモンの保存先からビルドする（項目を消すフラグは無い。6.12の255）。ビルドの記録と、予約の公開をしないことの残りは6.12の257。
- 用途：ステージングのビルド（上記の `-url` と、「設定の例」）と、`whiteroom doctor` が見ないもの（テンプレートの実行・画像。下記）の確かめ。

**`whiteroom rollback`**

```text
whiteroom rollback OUT [RELEASE]
```

出力先 `OUT` の公開中のリリースを、残っているリリース `RELEASE` に切り替える（`OUT/current` を変える。4.4の「ロールバック」）。`RELEASE` は、`whiteroom build` か `whiteroom serve admin` が作った名前。省くと、公開中のリリースがあって、公開中でないリリースが、ただ1つのとき、それ（2つ以上あれば、名前を挙げて、`RELEASE` を求め、無ければ、`no release to roll back to: no other release is left`。公開中のリリースが無いときは、残っているリリースが1つでも、名前を挙げて、`RELEASE` を求める：`no release is published, so there is no release to go back to: give RELEASE, one of …`。どれも1）。ビルドは、置き換えたリリースを残す（4.3）ので、戻した後に、もう一度戻すと、元に戻る。

- デーモンに繋がず、設定ファイルを読まない。ビルドも、`Publisher` も通さない：記録（`release.rollback`。7.4）を足さず、動いている `whiteroom serve admin` の自動のビルドも、止めない。そのサーバーは、次のビルドで、戻したリリースを置き換える。止めて戻すのは、管理 API（`POST /api/releases/{name}/rollback`。9.7）。コマンドの操作を、記録するか、は6.12の240。
- 出力：切り替えたら、標準出力に `rolled back to release NAME in OUT (was BEFORE)`（公開中のものが無かったときは、`(was …)` なし）と、標準エラーに、動いているサーバーが置き換えることの警告を1行（`whiteroom rollback: warning: a running whiteroom serve admin replaces this release in its next build; to keep it, roll back through the admin API, POST /api/releases/{name}/rollback, which stops the builds until they are resumed`）。すでに公開中なら、`release NAME in OUT is already published` だけで、0。`BEFORE` と、省いた `RELEASE` の選び方は、出力先のロックを取る前に見た一覧によるので、その間に、別のビルドが公開すると、`BEFORE` が、切り替える直前のリリースでないことがある（切り替えは正しい。6.12の264）。
- 失敗（1）：`OUT` が無い、リリースの名前が正しくない（16桁の16進数でない。`invalid release name "x"`）、そのリリースが `OUT` に残っていない、`OUT` を別のビルドかロールバックが使っている（待たずに断る）。`OUT` を書かないことと、引数が3つ以上は、使い方の誤り（2）。
- `whiteroom serve public` が `OUT` を配信していれば、戻した後の最初のリクエストから、戻したリリースを配信する（9.5）。

**`whiteroom backup`**

```text
whiteroom backup [-config FILE] [-db DIR] DEST
```

デーモン（ソケットディレクトリ `DIR`）のデータディレクトリのバックアップを、`DEST` に取る。デーモンが、バックアップのファイルを、ソケットで送り、このコマンドが、`DEST` に書く（コマンドは、データディレクトリを開かない）。`DEST` は、引数だけで決め（設定ファイルには書けない）、無いか、空のディレクトリ。親のディレクトリは、あること（無ければ、1で断る。親は作らない）。`DEST` が無ければ、`DEST` だけを、モード0700で作り、親のディレクトリを同期する（`DEST` の名前を、ディスクに置く。3.4の「作る」）。`-config` と `-db` は、ほかのコマンドと同じ（上記）。

- 動き：読み手用のソケットに繋ぎ、デーモンが始めたときの、最後の永続的なコミットまでを写す（`store.Backup`。3.6の「メンテナンスコマンド」）。動いている `whiteroom serve admin` が、その間も書き続けてよく、コマンドは、保存先に何も書かない。デーモンは、`Backup` を、書くプロセスの最後のコミットから写し、エンジンの読み手を開かず、`Commit` を待たせない（3.6の「メンテナンスコマンド」「計測結果」。330MiBのデータディレクトリを、コア版エンジンで写すと、`Backup` の間に送った `Commit` の最長は、中央値で14.1ミリ秒（9回の範囲は9.92〜40.4）、写すのは0.682〜0.782秒、メモリの最大は約100MiB。2026-12-07。1つのマシン。エンジンの読み手があったときは、`Commit` が最長62〜116ミリ秒待ち、写すのは0.774〜0.859秒、メモリの最大は約200MiBだった。2026-11-16）。バックアップは、データディレクトリと同じ形（`logdb/` と `files/`）で、テーブルスキーマのバージョンも、エンジンのフォーマットバージョンも、そのまま（3.4の「テーブルスキーマのバージョン」のとおり、同じ版か、後の版の本体で開ける）。バックアップも1つのデータディレクトリなので、デーモンを、その上で動かせる（下記の「バックアップの検証」）。
- 入るもの：文書・履歴・リビジョン・原本・アカウント・セッション・ログイン履歴とアクティビティログ（パスワードのハッシュ、セッションのハッシュ、アドレスとログイン名などの個人情報も）。入らないもの：出力先・画像のキャッシュ・スキーマファイルとテーマ（開発者のファイル。Gitなどで持つ。6.6.8）・外に書き出したチェーンヘッド。そのため、バックアップは、データディレクトリと同じに守る（ディレクトリ0700・ファイル0600。3.4）。置き場所・世代・暗号化は、使う人が決める（6.12の258）。
- 標準出力：`backed up the store of DB to DEST`、続けて、バックアップのチェーンヘッドを、記録のあるログごとに1行（`audit head <ログ> <番号> sha256:<16進数>`。最初の行は頭ではない）。チェーンヘッドは、個人情報を持たない。そのまま `whiteroom doctor -heads` に渡せる（頭ではない行は、読み飛ばされる）ので、ファイルに残す（`| tee heads1.txt`）。バックアップとは別の場所に残す。標準エラーには、何も書かない。
- 失敗：`DEST` が、ディレクトリでないもの・空でないディレクトリ、親が無いときは、何も作らずに、1で終わる（`whiteroom backup: backup1: not empty; DEST must be missing or an empty directory`）。`DEST` は、デーモンに繋ぎ、テーブルスキーマのバージョンと `DEST` の場所（下記）を確かめてから作るので、それより前の失敗（デーモンに届かない・デーモンが30秒答えない・テーブルスキーマのバージョンが古い・`DEST` がデータディレクトリの中）も、何も作らずに、1で終わる（デーモンに届かないとき：`whiteroom backup: DIR: cannot reach the daemon: dial unix DIR/reader.sock: connect: no such file or directory`。30秒、答えないとき：`whiteroom backup: DIR: cannot reach the daemon: the daemon has sent nothing for 30s`。上記の「終了コード」）。`DEST` を作った後の失敗（写している途中の、デーモンの停止と、30秒、何も送らないこと（バックアップの位置が決まるまでに止まったデーモンも、合図が途切れて30秒で切れ、同じ文で）と、取り消し）は、この実行が作ったものだけを消して（`DEST` が無かったなら、`DEST` も）、1で終わる。`DEST` を書かない・2つ以上書く・ソケットディレクトリを決めていないのは、使い方の誤り（2）。
- テーブルスキーマのバージョンが7より前の保存先は、写せない（監査の記録のチェーンヘッド行が無く、バックアップのチェーンヘッドを読めないため。何も作らずに、1で終わる：`whiteroom backup: the store has a table schema before 7, which has no rows of the heads; open it as its writer once to upgrade it`）。先に、`whiteroom serve admin` で1度繋ぐ（書き手として繋ぐと、テーブルスキーマのバージョンが上がる。3.4）。保存先がまだ無いデータディレクトリ（`whiteroom-db init` の後で、`whiteroom init` の前）も、何も写さずに断る（`whiteroom backup: DIR: not a store of whiteroom (no schema version)`）。
- 動いているデーモンの保守（`whiteroom-db compact`・`gc`）が、エンジンのロックを待つ約2秒の間は、`whiteroom backup: the engine failed` で、1で終わる（3.6の「メンテナンスコマンド」）。
- `DEST` の場所（#124）：`DEST` が、デーモンのデータディレクトリそのものか、その中なら、何も作らずに、1で断る（`whiteroom backup: DATA/files/b: DEST is in the data directory of the daemon`）。デーモンが `Hello` の答えで伝える、データディレクトリの識別（デバイス番号と inode。Linuxだけ）を、`DEST` と、その親（シンボリックリンクと `..` は、カーネルのとおりに解く。`DEST` が無ければ、親から）と比べる（3.6の「メンテナンスコマンド」）。データディレクトリそのものは、空でないので、その前に断る（`not empty`）。別のマウント名前空間で動くデーモン（コンテナーなど）は、デバイス番号が違いうるので、確かめが効かない：`DEST` を、データディレクトリの中に置かない。理由：デーモンは、`files/` を、名前の順にたどって送り、コマンドが `DEST` に書いたものに、たどっている先で出会うと、それも送る。直す前は、`DEST` を `files/` の中（`<データのディレクトリ>/files/b`）にした実行は、終了コード0で終わり、`b/` は、保存先の `files/` に残って、あとのバックアップも、それを持った（次に `files/c` に取ると、`c/` の中に、`b/` と、原本が重なって入った）。バックアップの中に、原本が何重に入るかは、デーモンが、そのディレクトリを読むときに、コマンドが、そこまでに何を書いていたかで決まり、上限の保証は無かった（サンプルサイトの6つの原本で、2026-11-16の、窓の前の木では3重、後の木では5回とも1重。2026-11-17の `main` では、`files/c` のバックアップに12）。設定の例（別のUnixユーザーで、データディレクトリが0700）では、`DEST` のユーザーが、データディレクトリに書けないので、権限も `DEST` を断る。
- 記録：保存先にもバックアップにも、記録（7.4の操作 `backup`）を足さない。読み手のプロセスは、保存先に書けないため（6.12の234）。残りの論点（世代・圧縮・暗号化・`Check` を動かさないこと・同じ `DEST` に、同時に書くプロセスがあるときの後始末）は6.12の258。
- フォーマットバージョン：バックアップは、セグメント・チェックポイント・オブジェクトのファイル形式の版を、そのまま持ち、`head` だけ、デーモンの版で書く。そのため、フォーマットバージョンを上げた後に、前のリリースに戻すには、上げる前に取ったバックアップを使う（下記の「戻す手順」）：上げた後に取ったバックアップは、`head` が、現在のバージョンなので、前のリリースは、何も変えずに拒否する。上げる前に、バックアップを取る（案。#145 の計画への答え（2026-12-01）で決めた）。
- バックアップの検証（案。#70 の計画への答え（2026-11-23）で決めた）：(1) まず、デーモンを動かさずに、`whiteroom-db check -data COPY`（上記）で、バックアップを、何も変えずに確かめる。(2) 続けて、もう1つのデーモンを、別のソケットディレクトリで、バックアップの上で動かし（`whiteroom-db serve -data COPY -db OTHER`）、`whiteroom doctor -db OTHER -heads HEADS`（下記）で、表の行（インデックス・監査・文書が指す原本）と、チェーンヘッドを確かめる。この順にする理由：(2) のデーモンは、書き手として開くので、切れかけのログの末尾を切り、`head` を書き直し（3.5の「復旧」）、バックアップを、確かめる前に変えてしまう。最後のセグメントが欠けたバックアップと、最後のレコードが切れたバックアップは、デーモンが、1つ前のコミットまでで開け、`whiteroom doctor` は、`-heads` に、バックアップを取ったときのチェーンヘッドを渡さなければ、問題を示さない（2026-11-23に、動かして確かめた。下記の「例」）。`check` は、どちらも、デーモンが開く前に示し、バックアップを変えない。`check` が確かめないもの（表の行・テーブルスキーマのバージョン）は、上記の `check` の説明。`backup` は、バックアップを確かめない。バックアップから同じ名前のリリースをビルドできることは、テストが確かめる（`cmd/whiteroom` の `TestBackupBuildsSameRelease`。10章）。

壊れたときの選び（案。#144 の計画への答え（2026-11-25）で決めた）：バックアップがあり、バックアップを取った後の書き込みを、失ってよいときは、バックアップから復元する（下記の「戻す手順」）。バックアップが無いか、バックアップの後の書き込みを残したいときは、`whiteroom-db repair`（上記）で、読めるものを残して直す。まず、`-apply` なしで、落とすものと、失うものを見る：`lose:` の行は、`-truncate` が失う、読めるコミットの数を示し、バックアップから復元すると失うものと、比べられる。`repair` が直さないもののうち、失ったオブジェクトと原本を指す行は、修復の後に、バックアップがあれば、`whiteroom recover`（下記）で戻せる：バックアップを取った後の書き込みは、残り、戻すのは、失ったものだけで、バックアップにもないものは、戻せないので、`whiteroom accept-loss`（下記）で、現在のバージョンなどを失った文書を、読める前の版に戻すか消し、失ったものを、問題でなく、告げることにする（#151。6.12の294）。ほかの、前からある飛び・問題のまま残すと決めたハッシュチェーンの問題など（前からある飛びは、`whiteroom-db accept-break` が認める）は、`whiteroom doctor` が示し続け、ベースを覆うチェックポイントの無い保存先は、`repair` が断るので、バックアップから復元する。

戻す手順（前のリリースに戻すときも、版を上げる前に取ったバックアップを、この手順で置く。バックアップそのものを戻すコマンドは無い。バックアップを、データディレクトリの場所に置くこと。失ったオブジェクトと原本だけを戻すのは、`whiteroom recover`。バックアップにもないものを認めるのは、`whiteroom accept-loss`。3.5の「移行・バックアップ・リストアの条件」）：

1. 管理サーバーを止める（`whiteroom serve admin` を、Ctrl-C か SIGTERM で止める）。続けて、デーモンを止める（`whiteroom-db serve` を、同じに止める。止めるときに、最後の頭が、標準エラーに書かれる）。動いているプロセスは、開いたときのデータディレクトリのつもりで書き続けるため。
2. 壊れたデータディレクトリを、別の名前に変えて残し（`mv data data.old`）、バックアップを、その場所に置く（`cp -a backup1 data`。モードを保つ：ディレクトリ0700・ファイル0600。持ち主は、デーモンのユーザー（`logdb/` と `files/` だけでなく、データディレクトリそのものも：書けなければ、デーモンは、`whiteroom-db cannot write in the data directory` で、起動しない）：別のUnixユーザーに分けた形では、デーモンのユーザーで写すか、root で持ち主を替える。動かしていない。6.12の262）。
3. 置いたバックアップを、デーモンを動かす前に確かめる（`whiteroom-db check -config whiteroom.yaml`。上記の `check`）。問題があれば（1で終わる）、デーモンを起動せず、バックアップを置き直すか、ほかのバックアップを使う（デーモンが開くと、切れかけの末尾を切り、バックアップを変えてしまう）。
4. デーモンを起動する（`whiteroom-db serve`）。
5. `whiteroom doctor -config whiteroom.yaml -heads HEADS SITE` で確かめる（`HEADS` は、`backup` が標準出力に書いたチェーンヘッド行のファイル。それより前に書き出したチェーンヘッドを、足してもよい）。問題が無ければ（0）、次へ進む。
6. 管理サーバーを起動する。

戻した後に起こること：バックアップは、取ったときの保存先そのものなので、アカウントとセッションの行も、バックアップのときに戻る（パスワードの変更は、2026-11-16に、デーモンを通して動かして確かめた。ほかは、2026-11-14に、デーモンを入れる前の形で、この順に動かして確かめた：ログアウトで終えたセッション、バックアップの後に作ったセッション、無効化。どれも、行を書き戻すだけなので、デーモンを通しても、同じ理由で、そうなる）。

- バックアップの後に終えたセッション（ログアウト・再設定・無効化で終えたもの）は、期限の中なら、また使える。バックアップの後に作ったセッションは、無い（ログインし直す）。
- バックアップの後に変えたパスワードは、バックアップのときのものに戻る（新しいパスワードでは、ログインできない）。
- バックアップの後に無効にしたアカウントは、有効に戻る（バックアップの後に消したアカウントも、戻る。バックアップの後に作ったアカウントは、無い）。
- バックアップの後の文書・メディア・記録は、無い。
- いまのコードでできる直し方：アカウントごとに、`whiteroom account reset LOGIN`（パスワードを決め直し、そのアカウントのセッションをすべて終える。サーバーを止めて動かす。下記）か、管理 API の `POST /api/accounts/{id}/reset`・`POST /api/accounts/{id}/disable`（どちらも、そのアカウントのセッションをすべて終える。9.7）。すべてのアカウントのセッションを、1度に終える口は、無い（6.12の259）。
- `whiteroom doctor -heads` には、バックアップを取ったときまでの頭（`backup` が書いたチェーンヘッドと、それより前に書き出された頭）を渡す。バックアップの後に、デーモンが書き出したチェーンヘッドは、戻したハッシュチェーンに無いので、`audit` の問題として示される（正しい動き。`TestDoctorHeads`）：`audit: audit log "activity": the head kept outside the store is record 7, but the log ends with record 4 (event 9)`。

**`whiteroom doctor`**

```text
whiteroom doctor [-config FILE] [-db DIR] [-heads FILE] [-theme DIR] [-url URL] [SITE]
```

デーモン（ソケットディレクトリ `DIR`）の保存先の問題を調べて、示す。何も直さない（壊れた保存先を直すのは、`whiteroom-db repair`。上記の「`whiteroom-db`」。#144。失ったオブジェクトと原本を、バックアップから復元するのは、`whiteroom recover`。バックアップにもないものを認めるのは、`whiteroom accept-loss`。どちらも下記。#149・#151）。

| 引数・フラグ | 内容 | 省略したとき |
| --- | --- | --- |
| `SITE` | スキーマファイルとテーマを読むディレクトリ。あれば、公開するものの検証もする | 設定ファイルの `site`。無ければ、サイトを確かめない（`.` にはしない） |
| `-config FILE` | 設定ファイル（上記） | 読まない |
| `-db DIR` | 調べる保存先のデーモンの、ソケットディレクトリ | 設定ファイルの `db`（必須） |
| `-heads FILE` | 保存先の外に書き出したチェーンヘッドのファイル。`-` は標準入力 | 照らさない |
| `-theme DIR` | `SITE/theme` の代わりのテーマ（`SITE` のときだけ） | 設定ファイルの `theme`、無ければ `SITE/theme` |
| `-url URL` | サイトのURLの上書き（`SITE` のときだけ。上記の「環境ごとの `url`」） | 設定ファイルの `url` |

- 動き：読み手用のソケットに繋ぎ、保存先に何も書かず、何も直さない（`whiteroom serve admin` が動いていてもよい）。`engine` の確かめは、デーモンの `Verify`（3.6の「メンテナンスコマンド」）で、デーモンが、すべてのログをディスクから読み直す間、デーモンの `Commit` を待たせる（管理サーバーの書き込みも、その分、待つ。読みは続く）。1回の `doctor` が待たせるのは、`Verify` の1回分：330MiBのデータディレクトリで、`Verify` は0.189〜0.260秒、その間に送った `Commit` は、197〜256ミリ秒待った（2026-11-16。1つのマシン。ほかの大きさでは、測っていない。3.6の「計測結果」）。`Verify` の時間と、その間の最大のメモリは、データディレクトリの大きさに比例し、2.8GiBで、冷えたとき約2.7秒、約4.2GB（2026-11-23。88MiBから2.8GiBで測った。3.6の「計測結果」）。`Verify` は、最初の問題だけを示す：問題のすべてを、場所つきで示すのは、`whiteroom-db check`（上記。デーモンが動いていないデータディレクトリに）。
- 費用：`engine`・`index`・`history`・`original` の確かめ（`store.Check`）にかかる時間は、サンプルサイトだけ（投稿0件）・投稿1,000件・5,000件・20,000件の保存先で、7.6ミリ秒・315ミリ秒・1,524ミリ秒・6,051ミリ秒（中央値。2026-11-23。1回ずつ。1つのマシンで、デーモンを、テストのプロセスの中に置き、ソケットファイルで繋いだ測り。3.6の「計測結果」）。`history` の領域と、前の版が指す原本の検証を足す前の、同じ測りは、5.2ミリ秒・286ミリ秒・1,393ミリ秒・5,591ミリ秒で、足して、投稿1,000件以上で、8〜10%、増えた。`audit` と `site` の確かめと、`-heads` の読みは、含まない。費用は、データディレクトリの大きさに比例する（原本の検証は、メディアの文書の、すべての版が指す原本の合計の大きさに比例する：置き換えた前の版の原本も、全体を読み、ハッシュを求める。測った保存先の投稿は、版を1つ、リビジョンを1つか2つ持ち、置き換えた原本が無いので、原本の大きいサイトと、原本を置き換えた履歴の長いサイトでの時間は、測っていない。6.12の260）。
- 見るもの：次の領域の順に調べ、領域ごとに、問題を示す。
  - `open`：デーモンに届かない（2秒待つ）か、30秒、答えないか、保存先を読めない（コミットがまだ無いときも）。ほかは、調べない。
  - `engine`：エンジンのログとオブジェクト（`Verify`。3.5）。セグメント1より古い版の、オブジェクトのファイルも、問題にする（`PATH: corrupt: format version 1, older than the first segment of its generation (2): a repair writes it again`。`whiteroom-db repair -apply` が、書き直す。案。#145 の測りの後）。
  - `index`：インデックスの行（`summaries`・`references`・最後の番号）が、文書から作る行と合うか（3.4の「インデックス」）。
  - `history`（案。#70 の計画への答え（2026-11-23）で決めた）：文書の、いまの行（`documents`）が、その履歴の最後の版と同じか。履歴の、削除マーカーでないすべての版と、すべてのリビジョンが指すオブジェクトが、あり、ハッシュが合うか（最後と公開中のリビジョンだけでなく）。エントリーごとのリビジョンの並び（`entryRevisions`）と、リビジョンの表が、両方向で合うか（3.4の「操作」の `Check`）。表 `lost` に印のある（`whiteroom accept-loss` が認めた。3.4の「損失の承認記録」）、保存先に無いオブジェクトは、問題にせず、告げることに数える（案。#151 の計画への答え（2026-11-30）で決めた。下記の「告げること」）。
  - `original`：メディアの文書が指す原本が、あり、ハッシュが合うか（3.4の「原本」）。現在のバージョンのものと、前の版だけが指すもの（置き換える前の版の原本）の、両方。後者は、問題の文に `only of earlier versions: media <ID> version <番号>` が付く。表 `lost` に印のある原本のうち、無いか、名前のハッシュと違うデータを持つか、大きすぎるものも、問題にせず、告げることに数える。印のある原本が、権限などで読めないだけのときは、問題のまま（`whiteroom recover` は、バックアップに無ければ、印があるので、それを示さない）（案。#151 の計画への答え（2026-11-30）で決めた。数えるのを、無い・違うデータ・大きすぎるものに限り、権限などで読めないだけのものを数えないのは、#151 のレビューの後）。
  - `audit`：監査の記録の鎖（`VerifyAudit`。7.4）。ログイン履歴の古い記録を消した後は、ハッシュチェーンの開始点から確かめ、承認済みの断絶と、修復が記した穴と、承認済みの連番欠落の後から確かめ直す。`-heads` があれば、その頭が、その番号の記録のハッシュと合うか。
  - `heads`：`-heads` のファイルの、チェーンヘッドとして読めない行と、頭が1つも無いこと。
  - `site`：`SITE` があるとき、公開するものを、ビルドが、リリースを書く前にする検証（`build.Check`。公開するドキュメントとスキーマ・参照・リダイレクト・出力するパス。4.3・6.7）で調べる。スキーマファイルや使う言語を変えた後に、通らなくなる公開中のものも、ここで分かる（6.9・6.12の109）。設定の文書が無い保存先は、`site: the store has no site settings` の1行。
- 見ないもの：下書きと、公開していないリビジョンの中身（オブジェクトのハッシュは、`history` が確かめるが、中身の検証は、しない）、どの文書も指さない原本（6.12の125）、アカウントとセッションの表、`serve admin` の設定（`-origin`・`-trusted-proxy` など。6.12の254）、テンプレートの実行と画像（ビルドが、検証の後にすること）。後の2つは、別の `-out` と `-cache` に、`whiteroom build -db` をして確かめる。
- 出力：問題は、標準出力に、1行ずつ、領域で始めて示す（`<領域>: <対象>: <理由>`か、`<領域>: <理由>`）。問題の行に、文書の中身は出ない。最後に、まとめの1行：`no problems found in DB`（0）、`N problems found in DB`（1）、1000件で止めたときは `stopped after N problems in DB`（1）。`DB` は、ソケットディレクトリ。
- 確かめを動かせなかったとき（`-heads` のファイルを開けない・`SITE` を開けない・中断など）：標準エラーに `whiteroom doctor: <理由>` を示し、まとめの行は示さず、1で終わる。デーモンに届かないときは、確かめが始まっていないので、`open` の問題（`open: DB: cannot reach the daemon: dial unix DB/reader.sock: connect: no such file or directory` と `1 problem found in DB`）で、1で終わる。デーモンが、接続を受けて、30秒、答えないときも、同じ（`open: DB: cannot reach the daemon: the daemon has sent nothing for 30s` と `1 problem found in DB`。30〜31秒の後）。確かめの途中で、デーモンに届かなくなったとき（要求が、30秒、答えられなかったときも。`Verify` と `Events` は、デーモンの合図が、30秒、途切れたとき）は、届かないことを、問題としては示さず、標準エラーに `whiteroom doctor: DB: cannot reach the daemon: …` を示して、まとめの行なしで、1で終わる（それまでに見つけた問題の行は、出ている）。`Verify` と、監査の確かめ（`Events`）の途中で止まったデーモンも、同じ（標準エラーに `whiteroom doctor: DB: cannot reach the daemon: the daemon has sent nothing for 30s`。2.6GBの保存先で、`Verify` の途中で止めると、止めてから30.67秒で、標準出力は空だった。3.6の「計測結果」）。止める合図（Ctrl-C）は、いつも先に効き、標準エラーに `whiteroom doctor: interrupted` を示して、まとめの行なしで、1で終わる（上記の「終了コード」）。`SITE` が決まらないときは、サイトを確かめるはずだった場合にだけ（保存先を読めて、問題が1000件に達していないとき）、標準エラーに、サイトを確かめなかったことの1行（`whiteroom doctor: note: no SITE, so the published documents are not checked against the schema file and the theme; give SITE, or site in the config file`）を示す（ほかに問題が無ければ、0）。
- 告げること（案。#70 の計画への答え（2026-11-23）で決めた）：問題ではないが、知っておくことは、標準エラーに、`whiteroom doctor: note: <文>` の行で示す。数えず、まとめの行も、終了コードも、変えない。ログイン履歴の古い記録を、`whiteroom-db compact` が消したこと（`audit log "login": the records before record 4 were deleted at 2026-11-24T02:42:03Z; the log is checked from record 4`）、削除が止まった後に、まだ残っている記録があること（`compact` が、それらを落とす形のときだけ（案。#147 のレビューへの答え（2026-11-25）で決めた）。テーブルスキーマのバージョンが、現在のバージョンより古い保存先（8〜10）は、書き手が、保存先を繋いで、版を上げた後に、`compact` が消すと言う：`whiteroom-db compact removes them after a writer has upgraded the store`）、承認済みの断絶と、承認済みの連番欠落（`whiteroom-db accept-break`）があること、修復時に失われたレコードの範囲（`whiteroom-db repair`）があること（行が続くときは、1つずつ、順に）、消した記録を指すので照らせなかった頭の数（文は7.4の「改ざんの検知」の「告げること」）、`whiteroom accept-loss` が認めた、失ったオブジェクトと原本があること（案。#151 の計画への答え（2026-11-30）で決めた）：表 `lost` に印のある、保存先に無いオブジェクトと原本の数を、ハッシュごとに数え（1つのオブジェクトを、複数の行が指しても、1つ）、監査の告げることの後に、1行 `whiteroom doctor: note: N objects and M originals that rows point at are lost, and whiteroom accept-loss has accepted the loss`（1つなら `1 object`・`1 original`。0の方も書く。例：`3 objects and 0 originals`）。その欠けは、問題の行にせず、問題の数（1000件の上限）にも、まとめの行にも、入れない。印のあるものが、保存先にあるときは、書かない。
- 終了コード：0（問題なし）、1（問題があるとき。確かめを動かせなかったとき）、2（使い方の誤り。`SITE` の無い `-theme`・`-url` も）。
- `-heads`：保存先の外に書き出したチェーンヘッドを、デーモンの標準エラーのログ（チェーンヘッド行のほかに、日時つきの行がある）と、`backup` の標準出力を、そのまま渡せる：`audit head ` を含む行だけを使い、ほかは読み飛ばす（`-` は標準入力。1行は1MiBまで）。ログイン履歴の古い記録を消した後は、ハッシュチェーンの開始点の1つ前の記録を指すチェーンヘッドは、始まりが持つハッシュと照らし、それより前の記録を指すチェーンヘッドは、記録が無いので、照らせず、数を告げる（上記の「告げること」。7.4）。チェーンヘッドとして読めない行は、`heads` の問題で、頭が1つも読めなければ、それも `heads` の問題（`heads: FILE: no line with a head of an audit log`）。journald から、サービスの行だけを取り出す例は、まだ無い（6.12の262）。
- バックアップの検証：デーモンを動かす前に、`whiteroom-db check`（上記）で、何も変えずに確かめ、続けて、バックアップの上で、もう1つのデーモンを、別のソケットディレクトリで動かし、そのディレクトリを渡す（上記の `backup` の「バックアップの検証」）。
- 例は、下の「例」（バックアップの検証・チェーンヘッドとの照らし合わせ・原本の欠けた保存先・古い記録を消した後の告げること・切れ目を認めること・壊れた保存先の修復・失ったオブジェクトと原本の、バックアップからの復元・バックアップにもないものを認めること）。

**`whiteroom recover`**

```text
whiteroom recover [-config FILE] [-db DIR] -from DIR
```

修復（`whiteroom-db repair`。上記）が落としたオブジェクトと、無いか壊れた原本を、バックアップの上のデーモンから戻す（案。#149 の計画への答え（2026-11-30）で決めた。6.12の291）。修復は、読めないオブジェクトを、エンジンの状態から落とし、`files/` の原本は変えず、表の行（インデックス・履歴・リビジョン・メディアの文書）も直さない（デーモンは、内容のモデルを知らないため）ので、行が指すオブジェクトと原本が、無いままになり、`whiteroom doctor` が示し続ける（`SITE` を渡すと、サイトを確かめられず、まとめの行なしで1で終わる）。その種類の今の文書を読むこと（`Documents`）も、保存先からのビルドも、失敗する（`documents "term\x00trm_…": the object sha256:… is missing`。下記の「例」）。バックアップにもないものは、戻せず、`whiteroom accept-loss`（下記）で認める。このコマンドは、保存先の側（`internal/store` の `Store.Recover`）で、内容のモデルを使って、その行を数え、`-from` のバックアップが、行が持つハッシュと同じハッシュのものを持っていれば、`-db` の保存先に戻す。戻すのは、ハッシュが同じものだけで、ほかは、何も書き換えない。

| 引数・フラグ | 内容 | 省略したとき |
| --- | --- | --- |
| `-config FILE` | 設定ファイル（上記。`db` を使う。ほかの項目は、型と範囲を確かめるだけ） | 読まない |
| `-db DIR` | 戻す保存先のデーモンの、ソケットディレクトリ。書き手として繋ぐ | 設定ファイルの `db`（無ければ、使い方の誤り） |
| `-from DIR` | バックアップの上のデーモンの、ソケットディレクトリ。読み手として繋ぐ | 必須（フラグだけ。設定ファイルには書けず、項目 `from` は、知らない項目として、2で断る） |

引数は取らない（書くと、`whiteroom recover: unexpected argument "x": the command takes flags only` と使い方を示して、2で終わる）。使い方の文（`whiteroom recover -h`）が正で、この節は、その要点と、理由。

- 動き：(1) 先に `-from` のデーモンに、読み手として繋ぐ。(2) `-db` のデーモンに、書き手として繋ぐ。(3) 保存先の行を読み、失ったものを数える。(4) バックアップから、失ったものを読み、戻す。(5) 両方を閉じる。デーモンは、どちらも、動かしたままにする。`whiteroom serve admin` は、止める：書き手の接続を持つため（下記の「断るもの」）。
- 数えるもの：オブジェクト：履歴のすべての版（削除マーカーを除く）と、すべてのリビジョンと、文書のいまの行が指すオブジェクトのうち、保存先に無いもの（`whiteroom doctor` の `history` と `index` の `the object … is missing`）。原本：メディアの文書の、すべての版（現在のバージョンと、前の版）が指す原本のうち、`files/` に無いか、名前のハッシュで、終わりまで読めないもの（`original`）。原本のハッシュは、メディアの文書のオブジェクトにあり、保存先が、そのオブジェクトを失っていれば、バックアップの、同じハッシュのオブジェクトから読む。読めない行・ハッシュの形式でない値は、`Check` と同じに、飛ばす。表 `lost`（3.4の「損失の承認記録」）に印のあるもので、保存先に無いものは、バックアップが渡せるときは、ほかと同じに戻し（その印を、戻すコミットで消す。原本の印は、最初のコミットで、オブジェクトを戻さないときは、記録と印の削除だけの `Update` で消す）、バックアップが渡せない（無い・別のデータ・メディアの文書のオブジェクトを失って、原本のハッシュが分からない）ときは、`lost:` の行に出さず、残る数にも入れない（案。#151 の計画への答え（2026-11-30）で決めた）。印の無い保存先の出力と順と数は、変わらない。
- 戻すもの：オブジェクトは、バックアップが、同じ名前（ハッシュ）で持ち、そのデータの SHA-256 が、名前と同じものだけ。原本は、バックアップが、同じ名前で持ち、バックアップからの読みが、終わりで、名前のハッシュと合うものだけ（合わなければ、保存先は、書きかけの原本を、`files/` に残さない）。バックアップに無いもの・バックアップが別のデータを持つか、読めないもの・メディアのオブジェクトが読めず、原本のハッシュが分からないものは、戻さず、`lost:` の行で示す（エラーではない）。バックアップは、どのバックアップでもよく（修復の前に取ったバックアップでも、後に取ったバックアップでも）、バックアップごとに動かせる：前のバックアップに無かったものを、次のバックアップから戻せる。
- 修復の前：保存先のエンジンが、まだ持っていて、読めないオブジェクト（修復の前の、傷んだデータ）は、戻さない（案。#149 の計画への答え（2026-11-30）で決めた）。エンジンが、状態にあるハッシュの `PutObject` を、何も書かずに通す（`internal/logdb` の `Tx.PutObject`）ので、書いても、読めないデータは、そのまま残るためで、`lost: object …: the store has it but cannot read it (…); whiteroom-db repair drops it, and then whiteroom recover restores it` と示し、先に `whiteroom-db repair` で落とし、その後に、もう1度動かす。それがメディアの文書なら、その原本のハッシュも分からず、`lost: the original of …` の行が足される。
- 書き込み順序と記録：原本を先に（`files/` に、一時ファイルを経て）、オブジェクトを後に書く。オブジェクトは、ハッシュの順に、バックアップから読みながら、64MiBまでずつ、1回の `Update` で書き（次の1つを足すと64MiBを超えるときは、そこまでで1回で、その1つは、バックアップから読み直して、次の `Update` の最初にする。1つで64MiBを超えるものは、それだけで1回。メディアの文書のオブジェクトも、同じ順に書く：原本のハッシュを得るために、先に1度読むが、データは持たず、ほかのオブジェクトと一緒に、ハッシュの順に、読み直して書く）、`Update` ごとに、記録 `store.recover`（7.4）を、同じコミットに足す：`detail` は、そのコミットで戻したオブジェクトの数（`objects`）と、最初のコミットだけ、戻した原本の数（`originals`）。ハッシュ・キー・データは、書かない。オブジェクトが無く、原本だけを戻したときは、`objects` が 0 の、記録だけの `Update` を1回。何も戻さないときは、何も書かない（2回目の実行は、何も書かない）。記録の `changed`（7.4）は、そのコミットが、オブジェクトを書いたか、最初のコミットで、原本の印を消したときだけ true（案。#151 のレビューの後）。
- 止まったとき：済んだコミットと原本は残り、もう1度動かせば、続きを戻す。原本を書いた後に、コミットが失敗すると、記録の無い原本が残る（次の実行の記録の `originals` に、その原本は入らない）。
- バックアップの用意：(1) `whiteroom backup`（上記）で、バックアップを取る。(2) バックアップを、デーモンを動かす前に、`whiteroom-db check -data COPY` で、何も変えずに確かめる（上記の「バックアップの検証」）。(3) `whiteroom-db serve -data COPY -db OTHER` で、バックアップの上で、もう1つのデーモンを動かす（`OTHER` は、保存先のソケットディレクトリと、別のディレクトリ。あらかじめ作る）。(4) `OTHER` を `-from` に渡す。バックアップの上のデーモンは、バックアップのファイルを変える（開くときに、切れかけの末尾を切り、閉じるときに、チェックポイントを書く）：バックアップを、何も変えずに読む道は、無いので、バックアップは、使い捨てにする（取り直せる）。`whiteroom-db repair -keep DIR` が残す、直す前の `logdb/` は、傷んでいるので、バックアップには使わない。バックアップのデーモンのユーザーと、ソケットの権限を、別のUnixユーザーに分けた形は、動かしていない（上記の「設定の例」と同じ）。
- 出力（標準出力。キーも値も、オブジェクトと原本のデータも、出ない）：1つずつの行と、最後の行。`REFS` は、それを指す最初の行（オブジェクトは `history KIND ID version N`・`revisions ID`・`documents KIND ID`、原本は `media ID version N`）で、2つ以上あれば、`, and N more` が付く。順は、保存先が読めないオブジェクト、バックアップが渡せないメディアのオブジェクト（原本のハッシュを得るための、先の読みで）、原本（ハッシュの順）、原本が分からないもの。そのあとは、オブジェクトを、ハッシュの順に読みながら、バックアップが渡せないものを、読んだときに、戻したものを、そのコミットの後に、コミットごとに、ハッシュの順に示す：コミットより先の、ハッシュの大きいオブジェクトの、渡せない行が、そのコミットの、戻した行より、先に出ることがある。戻した原本の行は、戻したオブジェクトの行より前に出る。

  | 行 | 意味 |
  | --- | --- |
  | `recovered: object HASH (REFS)` | 戻したオブジェクト |
  | `recovered: original HASH (REFS)` | 戻した原本 |
  | `lost: object HASH (REFS): the copy does not have it` | バックアップにもない |
  | `lost: object HASH (REFS): the copy has other data for it: REASON`・`…: the copy cannot read it: REASON` | バックアップが、別のデータを持つか、読めない（`REASON` は、バックアップのデーモンの、エラーメッセージで、バックアップのデータディレクトリのパスを含むことがある） |
  | `lost: object HASH (REFS): the store has it but cannot read it (REASON); whiteroom-db repair drops it, and then whiteroom recover restores it` | 修復の前の、読めないオブジェクト（上記） |
  | `lost: original HASH (REFS): the copy does not have it` | 原本が、バックアップにもない |
  | `lost: original HASH (REFS): REASON` | バックアップの原本が、名前と別のデータを持つか、読めない |
  | `lost: the original of REFS: the object of the medium is lost, so the hash of the original is not known` | メディアのオブジェクトが、戻せず、原本のハッシュが分からない |

- 最後の行と終了コード：何も失っていないか、失ったものが、すべて印のあるもので、バックアップに無いとき `nothing to recover in DB`（0）。失ったものを、残らず戻したとき `recovered N objects and M originals in DB from FROM`（0。1つなら `1 object`・`1 original`）。残るものがあるとき `recovered N objects and M originals in DB from FROM; K things are still lost: whiteroom doctor reports them`（1。1つなら `1 thing is still lost`。戻せたものが無いときも、同じ形。K は、表 `lost` に印の無いものだけを数える（案。#151 の計画への答え（2026-11-30）で決めた）：印のあるものは、`whiteroom accept-loss` が認めたので、数えず、終了コードにも入れない）。`DB` と `FROM` は、フラグか設定ファイルの値のまま。使い方の誤りは 2（`-from` が無い（`whiteroom recover: no copy: give -from DIR, the directory of the sockets of a daemon on a copy of the data directory`）・空・引数がある・知らないフラグ・ソケットディレクトリ（`-db`）を決めていない・設定ファイルの問題）。
- 断るもの（1。標準エラーに `whiteroom recover: <文>`。まとめの行は出ない。それまでの行は出ている）：`-from` のデーモンに届かない（約2秒待つ。`whiteroom recover: FROM: cannot reach the daemon: dial unix FROM/reader.sock: connect: no such file or directory`。バックアップに先に繋ぐので、`-db` の書き手のロックは取らず、保存先に何も書かない。両方に届かないときも、`-from` を言う）。`-db` の書き手が使用中（約2秒待って、`whiteroom recover: DB: another process is connected as the writer` と、`whiteroom recover: stop whiteroom serve admin on this store, and run the command again` の2行。この口は、管理 API には無いので、`whiteroom account` と違い、管理 API を勧めない）。`-db` に届かない・書き手のユーザーでない・デーモンが30秒、答えない（ほかのコマンドと同じ。上記）。`-from` と `-db` が、同じデータディレクトリ（`whiteroom recover: the copy is the store itself: both are in the same data directory`。デーモンが `Hello` の答えで伝える、データディレクトリの識別（デバイス番号と inode）を比べる。確かめの限りは、`backup` の `DEST` の場所と同じ（上記））。止める合図（Ctrl-C）：`whiteroom recover: interrupted`。
- 管理 API には出さない（案。#149 の計画への答え（2026-11-30）で決めた。9.7の「作らなかったもの」）：ファイルシステムの上のバックアップと、もう1つのデーモンが要る、サーバーの上の保守のため。
- 戻した後：`whiteroom doctor SITE`（上記）と、`whiteroom build -db`（上記）で確かめる。戻したものを指す行は、そのままなので、傷の前と同じ文書から、同じ名前のリリースができる（`cmd/whiteroom` の `TestRecover`。下記の「例」）。バックアップにもないものが残るときは、`whiteroom accept-loss`（下記）で認める。コマンドの記録 `store.recover` は、アクティビティログの記録なので、修復が記した穴が、ログの終わりの穴だったときは、この記録が、穴の次の記録になり、穴は、途中の穴になる（7.4の「修復が記した穴」）。`whiteroom doctor` の告げることは、その記録から確かめ直す、に変わる（下記の「例」）。
- 費用：測っていない。行と原本の読みは、`whiteroom doctor` の `history`・`original` と同じ（上記）で、バックアップからの読み（オブジェクトと原本）と、書き込みが足される。メモリ：持つオブジェクトのデータは、次のコミットの分（64MiBまで。1つで64MiBを超えるものは、それ1つ）と、足せなかった1つ（コミットの後に、読み直す）と、バックアップの読みの先読み（`dbclient` の `PrefetchObjects`。1つのトランザクションで64MiBまで。3.6）だけで、メディアの文書のオブジェクトも、データを持ち続けない。バックアップの `View` は、コミットのたびに終え、残りを、新しい `View` で、続きから読む（保存先のコミットの間、バックアップの `View` を、開いたままにしない）ので、コミットごとに、先読みの分（64MiBまで）が、読み直される。デーモンの `-max-staged`（置いたオブジェクトの合計の上限。既定は268435446バイト。3.6の「上限」）が64MiBより小さいと、その上限を超えるコミットは、`the staged objects would be over N bytes` で失敗する（保存先は、デーモンの上限を、外に出さないので、コマンドは、いつも、64MiBで切る）：`-max-staged` を、67108864以上にして、もう1度動かす（済んだコミットは残る）。インポート（`whiteroom init`）も、1回の `Update` で書くので、同じ上限に当たる（6.12の136）。

**`whiteroom accept-loss`**

```text
whiteroom accept-loss [-config FILE] [-db DIR] [-apply] [-all-originals-lost]
```

バックアップにもない、失ったオブジェクトと原本を認める（案。#151 の計画への答え（2026-11-30）と、#151 のレビューへの答え（2026-11-30）で決めた。6.12の294）。修復（`whiteroom-db repair`。上記）が落としたオブジェクトと、無いか壊れた原本は、バックアップがあれば、`whiteroom recover`（上記）が戻す。バックアップにもないもの（バックアップの後に保存した版・リビジョン・原本。バックアップが無いときの、すべても）は、戻せず、行は、それを指し続ける：現在のバージョンを失った文書は読めず（その種類の `Documents` も、保存先からのビルドも、`documents "term\x00trm_…": the object sha256:… is missing` で失敗する）、公開中のリビジョンか今の原本を失ったエントリーとメディアは、ビルドが失敗し、`whiteroom doctor` は、`index`・`history`・`original` の問題を、いつまでも示す。このコマンドは、保存先の側（`internal/store` の `Store.AcceptLoss`）で、内容のモデルを使って、その文書を、保存先がまだ持つもので直し（読める、まるごとの前の版に戻す・消す・リビジョンのバックアップを足す）、失ったオブジェクトと原本のすべてに、表 `lost`（3.4の「損失の承認記録」）の印を付ける。印のあるものは、`whiteroom doctor` が、問題でなく、告げることにし、`whiteroom recover` は、バックアップに無いものとして、示さず、数えない。バックアップは使わない。

| 引数・フラグ | 内容 | 省略したとき |
| --- | --- | --- |
| `-config FILE` | 設定ファイル（上記。`db` を使う。ほかの項目は、型と範囲を確かめるだけ） | 読まない |
| `-db DIR` | 認める保存先のデーモンの、ソケットディレクトリ。`-apply` なしは読み手として、`-apply` は書き手として繋ぐ | 設定ファイルの `db`（無ければ、使い方の誤り） |
| `-apply` | 示したことを、書く | 書かない（示すだけ） |
| `-all-originals-lost` | 今のメディアが指す原本が、すべて失われているときも、進める（下記） | 断る |

引数は取らない（書くと、`whiteroom accept-loss: unexpected argument "x": the command takes flags only` と使い方を示して、2で終わる）。`-from` は無い（知らないフラグで、2）。使い方の文（`whiteroom accept-loss -h`）が正で、この節は、その要点と、理由。

- 動き：(1) `-apply` なしは、読み手用のソケットに繋ぎ、何も書かず、テーブルスキーマのバージョンも上げない（テーブルスキーマのバージョン10の保存先は、10のまま）。`whiteroom serve admin` が動いていてもよい。(2) `-apply` は、書き手として繋ぎ（書き手のロックを取るので、`whiteroom serve admin` を止めて動かす。下記の「断るもの」）、`Open` が、テーブルスキーマのバージョンが10以下の保存先を、11に上げる（記録 `store.upgrade`。7.4）。(3) 保存先の行を読み、失ったものを数え、直すことを決め、`-apply` なしは、行を示して終わり、`-apply` は、書いてから、行を示す。示す行は、どちらも同じ順で、`-apply` の行は、足した版とリビジョンを、行の終わりに足したもの（下記の「出力」）。(4) 接続を閉じる。デーモンは、動かしたままにする。バックアップは使わず、`-from` も無い。

- `-apply` が書き手で、`-apply` なしが読み手である理由（案。#151 の計画への答え（2026-11-30）で決めた。`-apply` なしを読み手にしたことは、#151 のレビューの後）：`recover` は、失うものが無い（無いものを戻すだけ）ので、すぐ書くが、このコマンドは、現在のバージョンを動かし、文書を消す。そのため、`-apply` なしで、先に何をするかを見られるようにし（`whiteroom-db repair` と同じ。`-apply` なしの読み手は、書き手のロックを取らず、サーバーが動いていても動く）、書くときは、`-apply` を付ける。`-apply` が、サーバーを止めて動かす書き手なのは、計画を作ってから書くまでの間に、ほかの書き手が足したリビジョンなどを、見分けないため（書く文書のバージョンが、計画のときと変わっていれば、その文書を含むコミットを書かず、`whiteroom accept-loss: KIND ID: it has changed since AcceptLoss read it` を標準エラーに示して、まとめの行なしで、1で終わるが（前のコミットで書いた分は残る）、足したリビジョンは見分けない）。`-apply` を動かす前に、`-apply` なしで、行を読む。

- ふつうの流れ：`whiteroom-db repair -apply -keep DIR` で、直し（上記）、デーモンを動かし直し、バックアップがあれば、`whiteroom recover` で、バックアップにあるものを戻し、そのあとで、`whiteroom accept-loss`（見る）、`whiteroom accept-loss -apply`。バックアップがあるなら、`-apply` の前に、`recover` を済ませる：先に `-apply` すると、バックアップにあった現在のバージョンも、前の版に戻してしまい、後から `recover` しても、戻るのは、前の版になったオブジェクトで、現在のバージョンは、戻した版のまま。

- 見るもの：保存先のすべての文書の、現在のバージョン（`documents` の行）と、メディアの文書の現在のバージョンが指す原本と、エントリーの公開中・予約・最後のリビジョン。直すのは、今の文書が、失ったものを要るときだけ：(a) 現在のバージョンのオブジェクトが、保存先に無い。(b) エントリーの、公開中か予約したリビジョンのオブジェクトが、保存先に無い（エントリーの現在のバージョンは、読めても）。(c) メディアの現在のバージョンが指す原本が、失われている。(d) エントリーの、最後のリビジョンのオブジェクトが、保存先に無い。前の版・前のリビジョン・前の版だけが指す原本が無いだけのときは、文書を動かさず、印だけを付ける。

- 直し方（まるごとの版・戻す・消す・写す）：(a)(b)(c) は、失った版より前の、いちばん新しい、まるごとの版を、新しい版として、保存し直す（`revert`）。まるごとの版は、オブジェクトが読め、文書として読め、メディアなら原本が失われておらず、エントリーなら公開中・予約したリビジョンが失われていない版。前の版が、削除マーカーのときは、そこで止まって、消す（`delete`。削除の版を足す）。まるごとの版が1つも無いときも、消す。設定の文書だけは、保存先が消せない（`Delete` が断る）ので、直さず、`left` の行で示して、1で終わる（バックアップから復元するしかない）。すべての版が、失った公開中のリビジョンを公開しているエントリーは、今の状態と下書きが読めても、消す（案。#151 のレビューへの答え（2026-11-30）で決めた：行の文だけ、実際に合わせて、`no earlier version can be saved again` とする）。(d) は、読める最も新しいリビジョンのバックアップを、新しいリビジョンとして、エントリーに足す（`copy`）。読めるリビジョンが1つも無いエントリーは、最後のリビジョンを直せないので、消す（`delete: entry ID: the last revision REV is lost, and no revision can be read`。そのエントリーの、現在のバージョンや、公開中のリビジョンも失われていて、戻せる前の版があるときも、この行。戻せる前の版も無いときは、版の段が先で、`delete: entry ID: WHAT is lost, and no earlier version can be saved again`）。1つの文書に、(a)(b)(c) と (d) が重なれば、リビジョンを足して、版を戻す（記録は1件）。文書ごとに、バックアップを取ったときの状態に戻るのと同じで、バックアップの後の、ほかの書き込みは、残る。

- 保存した人：足す版とリビジョンの保存した人は、中身を書いた人（戻す版は、その版を保存した人。写すリビジョンは、そのリビジョンを保存した人。消す版は、失った版を保存した人）。このコマンドには、ログインした人が居ないので、`-by LOGIN` は取らない（予約の公開が、版の保存した人を、予約した人のままにするのと同じ。7.3・7.4）。

- 印：失ったオブジェクトと原本の、すべてに、表 `lost`（13）の印を付ける（オブジェクトを先に、ハッシュの順。次に原本。キーはハッシュだけで、どの文書が指すかは持たない）。読める文書に戻した後も、失った前の版・前のリビジョンの、オブジェクトと原本には、印が付く。保存先がまた持つもの（印のあるオブジェクトか原本が、あって、読めるようになったもの）は、印を消す（行には出ない。数は、最後の行に出る）。設定の文書を `left` にしたとき、その現在のバージョンのオブジェクトには、印を付けない（`whiteroom doctor` が、問題として、示し続ける）。印のあるものを、保存し直すか、メディアの文書を保存すると、その印は消える（3.4の「損失の承認記録」）：新しい失いを、隠さないため。

- 原本の読めないこと（案。#151 のレビューの後）：原本を、失ったとするのは、無い（`files/` に無い）か、名前のハッシュと違うデータを持つか、大きすぎる（`content.MaxMediaBytes`（64MiB）を超える。デーモンが、自分の上限で断る失敗も含む：`files/XX/<ハッシュ>: too large: N bytes (max M)` の N が、`content.MaxMediaBytes` を超えるときだけ。デーモンの上限が、それより小さいと、まるごとの原本も断られるので、そのときは、読めない原本になる）ときだけ。権限・入出力のエラー・ふつうのファイルでないものなど、ほかの理由で読めない原本は、失ったとせず、`left: original HASH (REFS): the store cannot read it (WHY): check files/ in the data directory, and run the command again` の行で示し、何も決めず、何も書かず（`-apply` でも）、印も付けず、1で終わる：読めないオブジェクトと同じ扱い。`files/` を直して、もう1度動かす。デーモンの `too large` の文を、文で見分けるので（デーモンの側にも、クライアントの文を見分ける前例がある。`dbwire` に符号は足さない：プロトコルのバイトを変えないため）、文が変われば、`TestAcceptLossUnreadableOriginal` の、大きすぎる原本が落ちる。

- 修復の前：保存先のエンジンが、まだ持っていて、読めないオブジェクトがあるときは、何も決めず、何も書かず（`-apply` でも）、印も付けず、`left: object HASH (REFS): the store has it but cannot read it (WHY); whiteroom-db repair drops it, and then whiteroom accept-loss accepts it` の行で示して、1で終わる。先に `whiteroom-db repair` で落とす（`recover` と同じ。上記）。

- すべての原本が無いとき（案。#151 のレビューへの答え（2026-11-30）で決めた）：今のメディアの文書が、原本を指していて（読める現在のバージョンから分かるものが、1つ以上あり）、そのすべてが失われているときは、`files/` が空か、ボリュームが付いていないのかもしれないので、`-apply` でも、`-apply` なしでも、何も書かず、まとめの行なしで、1で終わる：標準エラーに、`whiteroom accept-loss: every original that the current media point at is lost (N originals)`（1つなら `(1 original)`）と、`whiteroom accept-loss: check that files/ in the data directory has the originals (a volume that is not mounted, for one); give -all-originals-lost if they are lost`。原本が本当に、すべて失われたときは、`-all-originals-lost` を付けて、もう1度動かす。一部だけが無いときは、断らない。今のメディアが指す原本が分からないとき（メディアの文書のオブジェクトを、失ったときなど）も、断らない。

- 書き込み順序と記録：文書は、データの合計に、文書ごとに 4KiB を足した大きさが 64MiB までで、1コミットが4096文書までの組に分け（1つ目の文書は、いつも入る）、組ごとに1回の `Update` で書く。文書ごとに、記録 `store.revert`（7.4）を、同じコミットに足す。印は、65536行までの組ごとに、1回の `Update` で書き、組ごとに、記録 `store.acceptLoss`（7.4）を足す。`store.acceptLoss` は、ハッシュ・キー・データを書かない。`store.revert` は、ほかの保存の記録と同じに、`before`・`after` に、文書のバージョン番号とハッシュ（消したときの `after` は、番号だけ。現在のバージョンを失ったときの `before` のハッシュは、失ったオブジェクトのハッシュ）を持ち、キー・データは書かない（`detail` は、失ったものの種類と、戻したバージョン番号か、写したリビジョンの元のID）。組の大きさは、ターム（参照の少ない文書）で測ると、デーモンの既定の `Limits.Commit`（268435446バイト）の半分に収まる（1文書を消す操作は約920バイト、ロールバックは約1,230バイト、印の1行は約76バイトで、4096文書も65536行も、約5MBほど）：`TestAcceptLossCommitSize` が、小さい `Limits.Commit` のデーモンでも、組が通ることを確かめる。文書ごとの4KiBは、数えた見積もりで、参照の多い文書（項目の多いメニューなど）を消す・ロールバックの行は、それより大きいので、デーモンが、組を大きすぎると断ること（`dbclient.ErrTooLarge`）がある（案。#151 のレビューの後）。そのときは、2つ以上の文書の組を、前と後の半分に分けて、順に書き、分けても大きすぎれば、さらに半分に分ける。書く文書と記録は、分けないときと同じ（記録は文書ごと）で、行を示す順も変わらない。1つの文書だけで大きすぎるときは、`whiteroom accept-loss: the transaction is too large: N bytes (max M)` を標準エラーに示して、1で終わる（まとめの行は出ない。前の組で書いた分は残り、もう1度動かしても、同じ文書で、同じに終わる）。`TestAcceptLossCommitSplit` が、これを確かめる。組を足していく途中で失敗しても、書いた分は残り、もう1度動かせば、残りを、また見て、続きを書く（2回目は、書いた文書を、また直さない）。保存先の `ctx` が終わるか、デーモンに届かなくなると、`whiteroom accept-loss: <理由>` を標準エラーに示して、1で終わる（まとめの行は出ない。それまでの行は出ている）。止める合図（Ctrl-C）：`whiteroom accept-loss: interrupted`。

- 出力（標準出力。キーも値も、オブジェクトと原本のデータも、出ない）：1つずつの行と、最後の行。順は、文書を、種類とIDの順に（エントリーの `revert` か `delete` は、`copy` より先）、次に、印を（オブジェクトが先、原本が後。それぞれハッシュの順）、最後に、`left`（設定の文書）。`KIND ID` は、`term trm_…` のように、空白で区切る（設定の文書は `settings` だけ）。`WHAT` は、`version N`・`the published revision REV`・`the scheduled revision REV`・`the original HASH`・`the last revision REV` のどれかで、失ったもの。`REFS` は、それを指す最初の行（オブジェクトは `history KIND ID version N`・`revisions ID`・`documents KIND ID`、原本は `media ID version N`）で、2つ以上あれば、`, and N more` が付く（`recover` と同じ）。バージョン番号は、保存先の全体の通し番号で、文書ごとの番号ではない。`-apply` の後は、`revert` の行の終わりに ` as version P`、`delete` の行の終わりに `; deleted as version P`、`copy` の行の終わりに ` as revision R` が付く（足した版とリビジョン）。

  | 行 | 意味 |
  | --- | --- |
  | `revert: KIND ID: WHAT is lost; version M is saved again` | `WHAT` を失った文書を、前の、まるごとの版 M で、新しい版として保存し直す |
  | `delete: KIND ID: WHAT is lost, and no earlier version can be saved again` | 保存し直せる前の版が無い（削除マーカーで止まる）ので、消す |
  | `delete: entry ID: the last revision REV is lost, and no revision can be read` | 読めるリビジョンが無いので、エントリーを消す |
  | `copy: entry ID: the last revision REV is lost; revision R is saved again` | 最後のリビジョン REV を失ったエントリーに、読める最も新しいリビジョン R のバックアップを、新しいリビジョンとして足す |
  | `mark: object HASH (REFS)` | 失ったオブジェクトに、印を付ける |
  | `mark: original HASH (REFS)` | 失った原本に、印を付ける |
  | `left: settings: version N is lost, and no earlier version can be saved again: restore the store from a copy` | 設定の文書を、直せない（消せず、戻せる版も無い）。バックアップから復元するしかない |
  | `left: original HASH (REFS): the store cannot read it (WHY): check files/ in the data directory, and run the command again` | 失ったとはいえない、読めない原本（上記）。`WHY` は、エラーメッセージ |
  | `left: object HASH (REFS): the store has it but cannot read it (WHY); whiteroom-db repair drops it, and then whiteroom accept-loss accepts it` | 修復の前の、読めないオブジェクト（上記） |

- 最後の行と終了コード（`DB` は、フラグか設定ファイルの値のまま。`things` は、`revert`・`delete`・`copy`・`mark` の行の数で、`left` の行は数えない）：何も認めるものが無いとき `nothing to accept in DB`（0）。`-apply` なしで、あるとき `N things to accept in DB; whiteroom accept-loss -apply accepts them`（1つなら `1 thing to accept in DB; whiteroom accept-loss -apply accepts it`。0）。`-apply` で、認めたとき `accepted N things in DB`（0）。保存先が、また持つようになったものの印が、あるときは（行には出ない）、その後（`left` の句の前）に、`; removed K marks of things that the store has again`（`-apply` のとき。1つなら `1 mark`）か、`; whiteroom accept-loss -apply removes K marks of things that the store has again`（`-apply` なしのとき）が付く（`things` が 0 のときも。印が残ると、そのものをまた失ったとき、`whiteroom doctor` が、告げることにしてしまうので、`-apply` を動かす。印を消すだけでも、0）。`left` の行があるときは、その後に `; K things are left: whiteroom doctor reports them`（1つなら `1 thing is left`）が付き、1で終わる。例：`nothing to accept in DB`・`accepted 6 things in DB`・`nothing to accept in DB; whiteroom accept-loss -apply removes 1 mark of things that the store has again`・`accepted 2 things in DB; removed 1 mark of things that the store has again; 1 thing is left: whiteroom doctor reports them`・`nothing to accept in DB; 1 thing is left: whiteroom doctor reports them`。使い方の誤りは 2（引数がある・知らないフラグ・ソケットディレクトリ（`-db`）を決めていない・設定ファイルの問題）。2回目は、書いたものを、また書かず、`nothing to accept in DB`（0。`left` があれば、毎回、その行と1）。

- 断るもの（1。標準エラーに `whiteroom accept-loss: <文>`。まとめの行は出ない。それまでの行は出ている）：`-apply` で、書き手が使用中（約2秒待って、`whiteroom accept-loss: DB: another process is connected as the writer` と、`whiteroom accept-loss: stop whiteroom serve admin on this store, and run the command again` の2行。この口は、管理 API には無いので、`whiteroom account` と違い、管理 API を勧めない。`-apply` なしは、書き手のロックを取らないので、出ない）。`DB` に届かない・書き手のユーザーでない（`-apply`）・デーモンが30秒、答えない（ほかのコマンドと同じ。上記）。すべての原本が無いとき（上記）。止める合図（Ctrl-C）：`whiteroom accept-loss: interrupted`。

- 管理 API には出さない（案。#151 の計画への答え（2026-11-30）で決めた。9.7の「作らなかったもの」）：修復の後の、サーバーの上の保守で、現在のバージョンを動かし、文書を消すため（`recover`・`repair` と同じ）。

- 戻した後（案。#151 の計画への答え（2026-11-30）で決めた。戻した文書も、ほかの文書と重なりうることは、#151 のレビューの後）：`-apply` の後は、公開する内容が、戻した版のものになる：`whiteroom serve admin` を起動すると、その起動のビルドが、戻した内容（バックアップを取ったときの内容）を公開し、`whiteroom build -db` も同じ。消した文書のページは、無くなる。`whiteroom doctor SITE` と `whiteroom build -db` で確かめる。消した文書を参照する文書は、`whiteroom doctor SITE` と、ビルドの、サイトの問題になり（`revisions/rev_….json:5:33: /terms/works_category/0: term "trm_…" does not exist` など）、戻した文書も、ほかの文書と重なることがある（そのslugが、後から別の文書が取ったものと同じ、道が、リダイレクトの元と同じ、など）：管理 API で、人が直す。これは、残る論点（6.12の294）。印のある、失った前の版は、戻らない（`recover` も、バックアップに無いものとして、示さない）。

- 費用（案）：2026-11-30。1つのマシン（16のCPU。NVMe の ext4）で、デーモンを、テストのプロセスの中に置き、ソケットファイルで繋いだ測り（`-race` なし）。測ったのは、`Store.AcceptLoss` の時間と、ヒープの増えの最大で、コマンドの起動と、行を書く時間は含まない。測りの台本は、リポジトリに入れない。
  - (1) 時間とヒープ：サンプルサイトだけ（投稿0件）・投稿1,000件・5,000件・20,000件の保存先で、何も失っていないときと、エントリーの現在のバージョンのオブジェクトを失ったとき（1,000件。投稿0件の保存先は、サンプルサイトのエントリーのすべて、34件）を、`-apply` なしと `-apply` で測った。失った保存先は、オブジェクトを1つずつファイルに置くデーモン（失ったオブジェクトを作るため）で、ファイルを消し、修復してから測り、`-apply` は、1,000件を消し、1,000件に印を付ける（`-apply` の後の2回目は、何も書かない）。時間は中央値（3回。失ったものを直す `-apply` の1回と、その後の `-apply`（2回目）は、それぞれ、その1回の値）、ヒープの増えは、`HeapInuse` を5ミリ秒ごとに見た最大から、始める前を引いた値（3回の最大。その2つは、1回の値）。

  | 投稿 | 何も失っていない：`-apply` なし | 何も失っていない：`-apply` | 失った：`-apply` なし | 失った：`-apply`（1回） | 認めた後：`-apply`（2回目） |
  | --- | --- | --- | --- | --- | --- |
  | 0 | 3.1ミリ秒・1.0MiB | 2.9ミリ秒・0.6MiB | 3.6ミリ秒・0.9MiB | 38ミリ秒・1.4MiB | 3.0ミリ秒・0.5MiB |
  | 1,000 | 96ミリ秒・8.8MiB | 100ミリ秒・9.2MiB | 107ミリ秒・8.4MiB | 294ミリ秒・25.4MiB | 59ミリ秒・6.6MiB |
  | 5,000 | 350ミリ秒・27.9MiB | 313ミリ秒・28.6MiB | 316ミリ秒・26.9MiB | 485ミリ秒・31.6MiB | 306ミリ秒・24.9MiB |
  | 20,000 | 1258ミリ秒・95.6MiB | 1269ミリ秒・95.5MiB | 1259ミリ秒・95.9MiB | 1430ミリ秒・95.4MiB | 1224ミリ秒・93.8MiB |

  - 何も失っていない保存先を、オブジェクトの格納方式の既定（小さいものはログに置く。3.5）で測ると、`-apply` なしは、投稿0件・1,000件・5,000件・20,000件で、1.1ミリ秒・27ミリ秒・129ミリ秒・498ミリ秒、ヒープの増えは、0.8MiB・9.7MiB・28.8MiB・96.0MiB（`-apply` も、同じ）。置き場所が、1つずつのファイルだと、オブジェクトを開く回数が、時間を決めるので、約2.5〜3.6倍になる（上の表）。
  - 読み：時間も、ヒープも、保存先の文書の数に比例し、失った数には、ほとんど依らない（失ったものを直す書き込みの分だけ、`-apply` が長い：1,000件で、投稿1,000件の保存先は +187ミリ秒、20,000件の保存先は +171ミリ秒。どちらも、失った保存先の `-apply` なしとの差）。何も失っていない保存先の `-apply` は、何も書かず、`-apply` なしと同じ時間。`-apply` なしは、読み手として繋ぐ。
  - 測っていない：原本の大きい保存先（原本は、1つずつ全体を読み、ハッシュを求める。時間は、原本の合計の大きさに比例し、`whiteroom recover` と `whiteroom doctor` の `original` の確かめと同じ。上記。測ったサンプルサイトの原本は、小さい）、版が多い文書（戻す版を探すとき、履歴を歩く）、20,000件より大きい保存先、1,000件より多く失った保存先、デーモンを別のプロセスにしたときの時間。
  - (2) 保存の費用（印を消す規則と、開くときに行の有無を覚えること。3.4の「損失の承認記録」）：`internal/edit` の保存のベンチマーク（`WHITEROOM_EDIT_BENCH`。`AGENTS.md`。6.12の150）の、`SaveTerm`・`SaveRevision`・`CreateEntry`・`Publish`・`Unpublish` と、投稿を足す `Put` と `AddRevision` の組（`add`。1,000件ずつの `Update`）を、(a) 印を消す規則を足す前の、#151 の途中のコード（61928d7）、(b) いまのコードで、表 `lost` に行が無い保存先、(c) いまのコードで、表 `lost` に、最初から、印を1つ置いた保存先（すべての保存が、書くオブジェクトごとに、1回、行を読む）の3つで、投稿0件・1,000件・20,000件の保存先で動かした。0件と20,000件は、(a)(b)(c) を、この順に2回ずつ動かし、2回の値（ミリ秒。操作ごとの5回の中央値）を `・` で並べた。1,000件は、動かす順を変えて、(a) と (c) を16回、(b) を11回動かした中央値。デーモンは、テストのプロセスの中で、ソケットファイルで繋いだ。

  | 操作 | 投稿 | (a) 印を消す規則の前 | (b) いま・行の無い保存先 | (c) いま・行のある保存先 |
  | --- | --- | --- | --- | --- |
  | `SaveTerm` | 0 | 6.0・3.7 | 6.2・3.8 | 4.7・3.9 |
  | `SaveTerm` | 1,000 | 42（16回の中央値） | 43（11回の中央値） | 43（16回の中央値） |
  | `SaveTerm` | 20,000 | 804・784 | 798・784 | 778・799 |
  | `SaveRevision` | 0 | 7.0・5.1 | 6.8・5.7 | 7.7・4.8 |
  | `SaveRevision` | 1,000 | 34（16回の中央値） | 33（11回の中央値） | 34（16回の中央値） |
  | `SaveRevision` | 20,000 | 603・594 | 609・593 | 595・596 |
  | `CreateEntry` | 0 | 6.2・3.8 | 6.0・3.7 | 5.6・3.7 |
  | `CreateEntry` | 1,000 | 42（16回の中央値） | 43（11回の中央値） | 43（16回の中央値） |
  | `CreateEntry` | 20,000 | 789・797 | 788・794 | 775・783 |
  | `Publish` | 0 | 6.6・4.7 | 6.6・4.2 | 5.0・4.6 |
  | `Publish` | 1,000 | 53（16回の中央値） | 54（11回の中央値） | 53（16回の中央値） |
  | `Publish` | 20,000 | 1065・1058 | 1052・1052 | 1048・1043 |
  | `Unpublish` | 0 | 6.1・3.9 | 5.4・3.9 | 5.4・3.9 |
  | `Unpublish` | 1,000 | 45（16回の中央値） | 45（11回の中央値） | 49（16回の中央値） |
  | `Unpublish` | 20,000 | 792・803 | 801・809 | 800・791 |
  | 投稿を足す（`add`。`Put` と `AddRevision`） | 1,000 | 592（16回の中央値） | 596（11回の中央値） | 624（16回の中央値） |
  | 投稿を足す（`add`。`Put` と `AddRevision`） | 20,000 | 11941・11770 | 12033・11846 | 12310・12209 |

    - (b) は、(a) と同じ：どの操作も、どの大きさでも、差は、ゆれの中（1,000件の中央値の差は −1.4%〜+2.2%、20,000件の2回の平均の差は −0.8%〜+0.9%）。行の無い保存先の保存の費用は、変わらない。書き手の接続の要求の数も、(a) と同じ（1つの `Update` で、`Put`（エントリー）が9、`AddRevision` が9、2つのオブジェクトを戻す `Recover` が17）。
    - (c) は、書くオブジェクトごとに、1回の `Get`（要求1つ）が増える（`TestSaveReadsMarksOnlyWhenAny` が、`Put` と `AddRevision` の2つのオブジェクトで、印の無いとき n、あるとき n+2 の要求を確かめる）。`SaveTerm`・`SaveRevision`・`CreateEntry`・`Publish`・`Unpublish` は、書くオブジェクトが1つか2つなので、ゆれの中（1,000件の中央値の差は +0.3%〜+2.4%。`Unpublish` だけ +10%（45→49ミリ秒）だが、動かす順を変えると出ず、0件と20,000件にも出ないので、ゆれとみる）。投稿を足す `add` は、投稿1つで、オブジェクトを2つ書くので、1,000件で +5.5%（592→624ミリ秒。2,000回の `Get` で32ミリ秒、1回に約16マイクロ秒）、20,000件で +3.4%（2回の平均で、約11.9秒→12.3秒。4万回で約0.4秒、1回に約10マイクロ秒）。
    - 測っていない：印が、たくさんある保存先（印の数で、書くときの費用が変わるかは、測っていない。書くときに読むのは、書くオブジェクトの印の1行だけで、印の数によらないはず）、20,000件より大きい保存先、1つの `Update` に、もっと多くのオブジェクトを書く保存。

**`whiteroom account`**

```text
whiteroom account reset [-config FILE] [-db DIR] LOGIN
whiteroom account delete [-config FILE] [-db DIR] ID
```

アカウントの復旧のための、サーバー上のコマンド（7.3。システム `account.System` として動かす）。`-config` と `-db` は、ほかのコマンドと同じ。デーモンに、書き手として繋ぐので、書き手の接続を持つ `whiteroom serve admin` を止めてから動かす（デーモンは、動かしたままにする）。動いていると、約2秒待って、`whiteroom account reset: DB: another process is connected as the writer` と、サーバーを止めることと、管理 API で同じことができること（`POST /api/accounts/{id}/reset`・`DELETE /api/accounts/{id}`。別の管理者がログインできるとき）を言う1行を示して、1で終わる。デーモンに届かなければ、同じ2秒の後、`whiteroom account reset: DB: cannot reach the daemon: dial unix DB/writer.sock: connect: no such file or directory` で、1で終わる。デーモンが、接続を受けて、30秒、何も答えなければ、`whiteroom account reset: DB: cannot reach the daemon: the daemon has sent nothing for 30s` で、1で終わる。書き手のユーザーでなければ、すぐに `whiteroom account reset: the user 1000 is not the writer of this daemon` で、1で終わる。サーバーが動いている間は、デーモンを動かし直した後の、サーバーの書き手の接続が無い間も、断られる（サーバーが書き手のロックを持つ。上記の「`whiteroom serve admin`」）。

- `reset LOGIN`：ログイン名が `LOGIN` のアカウントに、新しいパスワードを決める。パスワードは、標準入力だけから読む（上記の「パスワードの入力」。促しは `New password for LOGIN: `）。パスワードは、先に `account.CheckPassword` で確かめる。アカウントを再設定して（パスワードを消し、セッションをすべて終える）、続けて、そのパスワードを設定する（再設定のトークンは、プロセスの中だけで使い、出力しない）。アカウントは、有効になる。最後の有効な管理者・招待されたままで、パスワードの無いアカウント・2つの手順の間で切れたアカウントにも使える。無効のアカウントは断る（`the account X (ID) is disabled: enable it first, with the admin API`）。読めない行が1つでもあれば、その ID を言って、止まる（`delete it with: whiteroom account delete -db DB ID`。`DB` は、空白などがあれば、シェルに貼れるように、`'…'` で囲む）。2つ目の手順に失敗すると、アカウントにパスワードが無いので、もう一度動かす（`the account X has no password now: run the command again`）。成功したら、標準出力に `reset the password of LOGIN (ID)`。記録は、`account.reset`（`system`）と `account.setPassword`（そのアカウント）。終わったセッションは、ログイン履歴の `session.end`（7.4）。
- `delete ID`：IDのアカウントを消す。読めない行（`reset` が名指しする `accounts "usr_…": invalid value`）は、その行だけを先に読み、ほかの行を読まずに消す。ほかのアカウントは、アカウントの規則（7.3の「無効と削除」）のとおり（最後の有効な管理者は消せない）。セッションは終わる。文書は変わらない（作った人・保存した人の記録は残る）。標準入力は読まない。成功したら、標準出力に `deleted account ID (LOGIN)`（読めない行は `deleted account ID (its row could not be read)`）。記録は `account.delete`（`system`）。
- アカウントの一覧を示すコマンドは無い（ログイン名は、管理 API の `GET /api/accounts` で見る。6.12の261）。
- 失敗（1）：アカウントが無い（`whiteroom account reset: no account has the login name "nobody"`）、デーモンに繋げない・デーモンが30秒、答えない・書き手の接続を取れない（上記）、`delete` の ID が無い（`whiteroom account delete: accounts "usr_…": not found`）。使い方の誤り（2）：`LOGIN`・`ID` が無い・2つ以上、ソケットディレクトリを決めていない。

**秘密**

コマンドは、パスワードとトークンを、引数・フラグ・環境変数・設定ファイルで受け取らず、標準出力・標準エラー・ログ・エラーメッセージに出さない（URLのパスとクエリにも入れない。9.7）。出す例外は、管理 API の、セッションのトークンを渡す `Set-Cookie` と、招待と再設定のレスポンスボディの `token` だけ（9.6・9.7。コマンドは扱わない）。

| もの | コマンドでの扱い |
| --- | --- |
| パスワード（`init`・`account reset`） | 標準入力だけ（端末では、エコーなし）。どこにも出さない（標準エラーには、促しの行だけ）。保存先には、ハッシュだけ（7.3） |
| 再設定のトークン（`account reset`） | プロセスの中だけで使う。出さない |
| セッションのトークン | コマンドは扱わない。管理 API の `Set-Cookie` だけ（9.6）。保存先には、ハッシュだけ |
| チェーンヘッド | 秘密ではない。個人情報も入らない（`backup` の標準出力と、`whiteroom-db serve` の標準エラー） |
| ログイン名・表示名・メールアドレス（`init` の引数） | 引数なので `ps` に見える。秘密ではないが、個人情報 |
| 設定ファイル | 秘密を書く項目は無い（パス・オリジン・URL・信頼するプロキシのアドレスは、秘密ではない） |
| `backup` のバックアップ | パスワードのハッシュ・セッションのハッシュ・監査の記録（アドレスとログイン名）が入る。データディレクトリと同じに守る |

ログインのAPIを `curl` で呼ぶときの、本文（`{"login": "…", "password": "…"}`）も、パスワードを含むので、権限0600のファイルに書き、`--data-binary @FILE` で渡す（コマンドの行に書かない）。

**設定の例**

デーモン・管理サーバー・コマンドと、下の設定ファイル形式は、2026-11-16に、Linuxで、1つのUnixユーザー（手元のユーザー）で、動かして確かめた（パスだけを、手元のものに替えて。「例」の出力は、そのときのもの）。ステージングの設定ファイルは、`socket` と `origin` を除いた形で、`whiteroom-db serve`・`doctor`・`build` に渡し、その出力先で `rollback` を動かして確かめた。`serve admin` に `url` を渡す形は、テスト `TestServeAdminURL` が確かめる。確かめていないのは、別のUnixユーザーとグループに分けた形：ユーザーとグループを作り、ソケットディレクトリとデータディレクトリの持ち主を替えるので、root が要る（この変更の確かめでは、使わなかった）。下の3つのユーザーと、ソケットディレクトリの持ち主とグループと、2つのソケットのグループは、設定の仕組み（`writerUser`・`writerGroup`・`readerGroup`、ソケットファイルのモード0660、データディレクトリの0700。3.6の「接続」）から書いたもので、動かしていない（6.12の262）。1つのユーザーで確かめたのは、次の2つ：`writerGroup` と `readerGroup` に、自分のグループを書くと、2つのソケットファイルが、モード0660と、そのグループで作られること。`-writer-user` に、別のユーザーの番号を書くと、書き手として繋ぐコマンド（`whiteroom account`・`serve admin`・`init`）は、`the user 1000 is not the writer of this daemon` で、すぐ1で終わり、読み手のコマンド（`doctor`・`backup`）は動くこと。確かめたNginxは1.30.6（root でないユーザー、127.0.0.1の空いたポート、httpで、`location` だけを置いたもの）。この確かめと、SSHのポート転送の確かめは、2026-11-14に、管理サーバーが、データディレクトリを直接開いていた形で動かしたもので、確かめたのは、管理サーバーのHTTPの側（`socket`・`origin`・`addr`・`trustedProxies` と `location`）。この側は、デーモンを入れても変えていないが、動かし直していない。TLS（`listen 443 ssl` と証明書）の設定は、書かない（9.3・9.6）。SSHのポート転送は、書き方をマニュアルで確かめただけで、動かしていない。

- 3つのプロセスと、Unixユーザー（9.2の分け方のとおり。ユーザーの名前は、例）：
  - デーモンのユーザー（例：`whiteroomdb`）：`whiteroom-db init`・`serve`・`compact`・`gc`・`check`・`accept-break`・`repair` を動かす。データディレクトリ（ディレクトリ0700・ファイル0600。3.4）は、このユーザーだけのもので、`/var/lib/whiteroom-db` も、このユーザーのもの。ソケットディレクトリ（例：`/run/whiteroom-db`）も、このユーザーが作る（デーモンは、作らない。`/run` は、起動のたびに空になるので、起動の手順（systemdのユニットは、まだ無い）が作る）：持ち主はデーモンのユーザー、グループは管理用のユーザーのグループ（例：`whiteroom`）、モードは0750（グループが、通れる）。デーモンを動かし直すときも、消さない（中の `writer.lock` を残す。3.6の「接続」）。デーモンが、ソケットファイルのグループを替える（`chown`）には、デーモンのユーザーが、そのグループ（ここでは `whiteroom`）に入っている必要がある（root で動かすなら、要らない）。
  - 管理用のユーザー（例：`whiteroom`）：`whiteroom init`・`serve admin`・`backup`・`doctor`・`recover`・`accept-loss`・`account`・保存先からの `build` を動かす。デーモンの `writerUser` に、このユーザーを書く（書き手として繋げるのは、そのユーザーだけ。既定は、デーモン自身で、それでは、管理サーバーは繋げない）。`writerGroup` と `readerGroup` に、このユーザーのグループを書き、2つのソケットファイル（モード0660）に、そのグループで繋げるようにする。出力先は、このユーザーが、umask 022 で書き（ディレクトリ0755・ファイル0644。4.3）、画像のキャッシュと、一時ファイルのディレクトリ（`tmp`）も、このユーザーのもの。
  - 公開用のユーザー（`whiteroom serve public` を動かすユーザーか、Nginx のユーザー）：出力先を読む。umask が 022 より厳しいと、出力先のモードが狭くなり、公開用のユーザーが読めない。公開用のサーバー（9.5）は、出力先だけを読み、保存先も、デーモンも開かない。
- 設定ファイル（本番）。デーモンと、管理サーバーと、コマンドが、同じファイル（例：`/etc/whiteroom/whiteroom.yaml`。秘密を書かないので、3つのユーザーが読めるモード0644）を、`-config` で読む（上記の「設定ファイル」。それぞれ、自分の項目を使い、相手の項目は、型と範囲だけを確かめる）。`socket` は、管理用のユーザーだけが書けるディレクトリに置く：

  ```yaml
  data: /var/lib/whiteroom-db/data
  db: /run/whiteroom-db
  writerUser: whiteroom
  writerGroup: whiteroom
  readerGroup: whiteroom
  site: /srv/whiteroom/site
  out: /var/www/whiteroom/out
  cache: /var/cache/whiteroom
  tmp: /var/lib/whiteroom/tmp
  socket: /run/whiteroom/admin.sock
  origin: https://admin.example.com
  ```

- 起動と停止の順（案。systemdのユニットは、まだ無い。6.12の262・269）：デーモンが先で、管理サーバーが後。止めるのは、逆の順。
  - 起動：(1) デーモンのユーザーで、ソケットディレクトリを作り（上記）、1回だけ `whiteroom-db init -config /etc/whiteroom/whiteroom.yaml`（データディレクトリを作る）。(2) デーモンのユーザーで、`whiteroom-db serve -config /etc/whiteroom/whiteroom.yaml`（動かしたままにする）。(3) 管理用のユーザーで、1回だけ `whiteroom init -config /etc/whiteroom/whiteroom.yaml -login … -name … -email … /srv/whiteroom/site`（最初の管理者と、サイトのインポート。パスワードは、標準入力）。(4) 管理用のユーザーで、`whiteroom serve admin -config /etc/whiteroom/whiteroom.yaml`。管理サーバーとコマンドは、デーモンに、2秒まで待って繋ぐので、(2) の直後に動かせる。
  - 停止：(1) 管理サーバーと、`whiteroom account` などの書くコマンドを止める。(2) デーモンを止める（Ctrl-C か SIGTERM。最後の頭が、標準エラーに書かれる）。逆にすると、管理サーバーは、書き込みの途中でデーモンを失い、そのコミットが確定したかどうかが、分からなくなることがある（3.6の「1回の保存の流れ」の「答えが来ないとき」）。起動のあとで、デーモンだけが止まったときは、管理サーバーは、止まらずに、503で答え、デーモンが戻れば、続けて動く（上記の「`whiteroom serve admin`」）。
- 設定ファイル（ステージング）。もう1つのデーモン（もう1つのデータディレクトリと、ソケットディレクトリ）と、もう1つの管理サーバーの組で、同じ形で、`data`・`db`・`out`・`cache`・`tmp`・`socket`・`origin` を変え、`url` を足す。`data` は、本番のバックアップを戻したもの（上記の「戻す手順」の2まで）：

  ```yaml
  data: /var/lib/whiteroom-db/staging/data
  db: /run/whiteroom-db-staging
  writerUser: whiteroom
  writerGroup: whiteroom
  readerGroup: whiteroom
  site: /srv/whiteroom/site
  out: /var/www/whiteroom-staging/out
  cache: /var/cache/whiteroom-staging
  tmp: /var/lib/whiteroom/staging-tmp
  socket: /run/whiteroom-staging/admin.sock
  origin: https://admin-staging.example.com
  url: https://staging.example.com
  ```

- リバースプロキシ（Nginx）の後ろで動かす：2つの形がある。どちらも、`location` に、`Host` と `X-Forwarded-For` の2行を書く（9.6の「プロキシが渡すもの」。書かないと、`Host` が上流のアドレスになり、管理サーバーは421で断る。`X-Forwarded-For` には、プロキシから見た相手が足されない）。本文の上限と、上流を待つ時間の2行は、9.6・9.7の「リバースプロキシ」のとおり。
  - ソケットで繋ぐ形（ほかのユーザーのいるマシンでは、こちらを使う。下記の「どちらを選ぶか」）：`serve admin` を、上の設定ファイル（`socket` と `origin`）で動かし、Nginxは、次の `location` で繋ぐ。`proxy_pass` の `unix:` の書き方は、Nginx の文書（https://nginx.org/en/docs/http/ngx_http_proxy_module.html の `proxy_pass`：「or as a UNIX-domain socket path specified after the word “unix” and enclosed in colons」。2026-11-14に確かめた）による。

    ```nginx
    location / {
        proxy_pass http://unix:/run/whiteroom/admin.sock:;
        proxy_set_header Host $http_host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        client_max_body_size 65m;
        proxy_read_timeout 120s;
    }
    ```

    ソケットのモードは0660なので、Nginxのユーザーが繋げるように、Nginxのユーザーを、管理用のユーザーのグループに入れるか、ソケットを置くディレクトリを、Nginxのユーザーが入っているグループの、setgidのディレクトリ（`chmod 2750`）にする（setgidのディレクトリの中で作ったソケットは、そのディレクトリのグループになる）。繋ぐには、ソケットファイルへの書き込みの権限と、そのディレクトリを検索する権限が要る（2026-11-14に、Linuxで、ファイルのモードを変えて確かめた。別のユーザーとグループから繋ぐことは、確かめていない。6.12の262）。ソケットに繋げるプロセスは、どれも `X-Forwarded-For` を書けるので、モードとグループで、繋げるものを、プロキシだけにする。ソケットから来た接続は、いつも信頼するプロキシとして扱う（9.6）ので、`trustedProxies` は、要らない。
  - loopbackのTCPで繋ぐ形：設定ファイル（上の本番のもの）の `socket` の行を、`addr` と、`trustedProxies` に `127.0.0.1` を書く行に替え、`location` の `proxy_pass` を `proxy_pass http://127.0.0.1:8081;` にする（ほかの4行は、同じ）：

    ```yaml
    addr: 127.0.0.1:8081
    trustedProxies:
      - 127.0.0.1
    ```

    `trustedProxies` を書かないと、起動のときに警告が出て、すべてのクライアントが、127.0.0.1（Nginx）として数えられる（2026-11-14に確かめた）。
  - どちらを選ぶか：loopbackのポートには、同じマシンのどのユーザーのプロセスも繋げる（ソケットのような、ファイルの権限が無い）。127.0.0.1 を信頼していると、そのプロセスは、`X-Forwarded-For` を偽って、クライアントごとの枠を逃れ、ログイン履歴に、偽ったアドレスを残せる（操作には、ログインが要る。9.6の「設定の責務」）。そのため、ほかのユーザーのいるマシンでは、ソケットを使う。別のマシンやコンテナのリバースプロキシから、TCPで繋ぐことは、できない（loopbackでないアドレスは、断る。6.12の254）。
  - 確かめたこと（2026-11-14。Nginx 1.30.6。同じマシンで、`curl --interface 127.0.0.2` から）：どちらの形でも、ログインして `GET /api/builds` を読め、ログイン履歴のクライアントは、Nginxから見た相手（127.0.0.2）になり、クライアントが書いた `X-Forwarded-For`（203.0.113.9）は使われない。`Host` の行を書かないと、421になる。オリジンが `https` のとき、Cookieの名前が `__Host-session`（`__Host-` で始まる名前）になる。Cookieは、いつも `Secure` つきで、curl は、`Secure` つきのCookieを、httpの接続では、ホストが `localhost`・`127.0.0.1` のときだけ保存する（下記）。ここでは、ホストが `Host` ヘッダーの `admin.example.com` になるので、保存されない。そのため、ログインの応答のヘッダー（`curl -D FILE`）の `Set-Cookie` の値を、`Cookie` ヘッダーで付け、`Origin` と `Host` のヘッダーも、`https://admin.example.com` に合わせて付ける。
- リバースプロキシを置かず、SSHのポート転送で開く（9.6の経路の2つ目）：サーバーを、既定の `127.0.0.1:8081` で動かし、手元で `ssh -N -L 8081:127.0.0.1:8081 USER@HOST` を動かして、起動メッセージのオリジン（`http://127.0.0.1:8081`）を開く。`-L [bind_address:]port:host:hostport` と `-N`（コマンドを実行しない）は、OpenSSH 10.5p1 の ssh(1) で、手元の側は、既定では loopback だけで待ち受けること（`GatewayPorts`）は、ssh_config(5) で、2026-11-14に確かめた。ブラウザーの `Host` と `Origin` が、オリジンと同じでないと、421か403になるので、手元のポートを変えるときや、`localhost` と書いて開くときは、`-origin` に、ブラウザーで開くもの（`http://localhost:9000` など）を書く。管理画面は、まだ無いので、開けるのは、APIだけ（9.6）。
- loopbackでないアドレスでは、待ち受けない（`-addr` が断る）。平文のhttpを、ネットワークに出さないため。
- 手元で確かめる：TCPなら `curl -H 'Origin: ORIGIN' http://127.0.0.1:8081/api/…`、ソケットなら `curl --unix-socket SOCKET -H 'Origin: ORIGIN' http://localhost/api/…`（`ORIGIN` は、起動メッセージのオリジン。`-origin` に、そろえる前の形で書いたときも、起動メッセージのものを使う。ホストは、`ORIGIN` のホストに合わせる）。curl 8.22.0 は、`Secure` つきのCookieを、`http://127.0.0.1:<ポート>` と、ソケット越しの `http://localhost` では、`-c`・`-b` のファイルに保存して送る（2026-11-14に確かめた）。ブラウザーが、`http://127.0.0.1:<ポート>` で `Secure` つきのCookieを扱うかは、確かめていない（9.6の「Cookie」）。systemdのユニットと、socket activationの例は、まだ無い（6.12の262）。

**例**

サンプルサイト（6.11。`internal/build/testdata/site/`）のバックアップに、サンプルテーマ（`internal/theme/testdata/example/`）を `theme/` として置いたディレクトリで（保存先に触れない例。2026-11-16に動かし直して、出力が前と同じことを確かめた）：

```text
$ whiteroom build
menus/mnu_01JC0000000000000000000001.json:10:5: /items/2: entry "ent_01JC0000000000000000000003" is not published; the item and its children are left out
menus/mnu_01JC0000000000000000000002.json:5:3: /location: the theme has no location "sidebar"; the menu is left out
redirects/rdr_01JC0000000000000000000006.json:5:3: /to: entry "ent_01JC0000000000000000000003" is not published; the redirect is left out
revisions/rev_01JB8X9Y3ZE5G8K1N4Q7S2V6W9.json:5:3: /template: the theme has no page template "standard"; rendered with entry.html
theme: no translation in en for the key "postedBy"; pages in en use its text in ja, the default language of the theme
published release … in out: 50 pages, 69 files, 5 warnings
$ whiteroom serve public
serving out at http://127.0.0.1:8080/
```

- もう一度 `whiteroom build` とすると、同じ警告の後に、`release … in out is already published: 50 pages, 69 files, 5 warnings` を示す（名前は、1回目と同じ）。
- リリースの名前（`…`）は省いた。名前は中身から作る（4.3の「リリースと切り替え」）ので、出力が変わると（Goのマイナー版を上げたときも）変わるため。

保存先を使う例。リポジトリの外のディレクトリに、上のサンプルサイトのバックアップ（サンプルテーマを `theme/` として置いたもの）を `site/` として置き、設定ファイル `whiteroom.yaml` を書く。ソケットディレクトリ（`/run/user/1000/whiteroom`）は、あらかじめ作っておく（`mkdir -m 0700 /run/user/1000/whiteroom`。デーモンは作らない）。2026-11-16に、1つのUnixユーザーで動かした出力で（起動メッセージの `engine: core` は、2026-12-06 に、コアを入れたビルドの形に直した）、リリースの名前・ID・時刻・チェーンヘッドのハッシュは `…` と省いた（`curl` は、`-w '\n'` で、本文の後に改行を足した）。待ち受けのポートは、`-addr 127.0.0.1:0`（OSが選ぶ）で動かしたので、実行のたびに変わる（何も書かなければ、`127.0.0.1:8081` と `127.0.0.1:8080`。起動メッセージは、そのアドレスになる）。`whiteroom-db serve` と `whiteroom serve admin` は、止めるまで動くので、それぞれ別の端末で動かし、ほかの行は、3つ目の端末で動かす。パスワードは、権限0600のファイル `password.txt` に書き、標準入力で渡した（端末では、`Password: ` と `Password (again): ` の2行を標準エラーに示して、エコーなしで、2回打つ。上記の「パスワードの入力」。この実行は、端末ではないので、促しは出ない）：

```text
$ cat whiteroom.yaml
data: data
db: /run/user/1000/whiteroom
site: site
out: out
cache: cache
tmp: tmp
$ whiteroom-db init -config whiteroom.yaml
created the data directory data
$ whiteroom-db serve -config whiteroom.yaml
serving the data directory data on the sockets in /run/user/1000/whiteroom (writer: user 1000; engine: core)
$ whiteroom init -config whiteroom.yaml -login admin -name 'Site Admin' -email admin@example.com site < password.txt
site/redirects/rdr_01JC0000000000000000000006.json:5:3: /to: entry "ent_01JC0000000000000000000003" is not published; the redirect is left out
initialized the store of /run/user/1000/whiteroom
created the administrator admin (usr_…)
imported the site site
$ whiteroom serve admin -config whiteroom.yaml -addr 127.0.0.1:0
serving admin of the store of /run/user/1000/whiteroom at http://127.0.0.1:44159 (listening on 127.0.0.1:44159)
```

- インポートの警告は、標準エラーに出る。`whiteroom init` は、`whiteroom-db init` が作ったデータディレクトリを、動いているデーモンを通して使う：先にデーモンが動いていること。
- デーモンを止める（Ctrl-C）と、デーモンの標準エラーに、チェーンヘッドの行が出る（起動のときと、1分ごとにも、変わったものだけ出る）：

```text
audit head activity 4 sha256:…
audit head login 1 sha256:…
```

別の端末で、管理 API を `curl` で呼ぶ。ログインの本文 `login.json`（`{"login": "admin", "password": "…"}`）は、権限0600のファイルに書く（上記の「秘密」）。`Origin` は、起動メッセージのオリジン：

```text
$ curl -sS -c cookies.txt -H 'Origin: http://127.0.0.1:44159' -H 'Content-Type: application/json' --data-binary @login.json -w '\n' http://127.0.0.1:44159/api/session
{"account":{"id":"usr_…","login":"admin","name":"Site Admin","email":"admin@example.com","role":"admin"},"session":{"authenticatedAt":"…","expiresAt":"…","idleTimeout":3600,"factors":["password"]}}
$ curl -sS -b cookies.txt -H 'Origin: http://127.0.0.1:44159' -w '\n' http://127.0.0.1:44159/api/builds
{"pending":false,"paused":false,"last":{"startedAt":"…","endedAt":"…","requests":[{"at":"…","reason":"start"}],"release":"…","changed":true,"pages":50,"files":69,"warnings":[…],"failed":false},"schedules":[]}
$ whiteroom serve public -addr 127.0.0.1:0 out
serving out at http://127.0.0.1:46729/
$ curl -sS http://127.0.0.1:46729/ | grep -o '<title>[^<]*</title>'
<title>株式会社〇〇</title>
```

- `warnings` は、起動のビルドの警告（上の `whiteroom build` の例と同じ5件）。ビルドの結果は、標準出力に出ず、`GET /api/builds` で読む（9.7）。

サーバーが動いている間に、バックアップを取り、別のデーモンで確かめる。`heads1.txt` は、`backup` の標準出力を、そのまま書いたもの（頭ではない最初の行は、`-heads` が読み飛ばす）。バックアップの上のデーモンは、別のソケットディレクトリ（`/run/user/1000/whiteroom-copy`。あらかじめ作る）で動かし、同じ形の設定ファイル `copy.yaml` で、デーモンにも `doctor` にも渡す：

```text
$ whiteroom backup -config whiteroom.yaml backup1 | tee heads1.txt
backed up the store of /run/user/1000/whiteroom to backup1
audit head activity 4 sha256:…
audit head login 1 sha256:…
$ whiteroom doctor -config whiteroom.yaml
no problems found in /run/user/1000/whiteroom
$ cat copy.yaml
data: backup1
db: /run/user/1000/whiteroom-copy
site: site
$ whiteroom-db check -config copy.yaml
no problems found in backup1
$ whiteroom-db serve -config copy.yaml
serving the data directory backup1 on the sockets in /run/user/1000/whiteroom-copy (writer: user 1000; engine: core)
$ whiteroom doctor -config copy.yaml -heads heads1.txt
no problems found in /run/user/1000/whiteroom-copy
```

- `whiteroom-db check` の行は、2026-11-24に、同じ形のバックアップで動かして確かめた（ほかの行は、2026-11-16）。`check` は、デーモンを動かす前に、バックアップを、何も変えずに確かめる（上記の「`whiteroom backup`」の「バックアップの検証」）。
- バックアップの上のデーモンを止めた後に `whiteroom doctor -config copy.yaml` を動かすと、デーモンに2秒届かずに、次のように示して、1で終わる：

```text
open: /run/user/1000/whiteroom-copy: cannot reach the daemon: dial unix /run/user/1000/whiteroom-copy/reader.sock: connect: no such file or directory
1 problem found in /run/user/1000/whiteroom-copy
```

バックアップの、最後のレコードが切れているとき（2026-11-24に、動かし直した：`backup1` を取り直し（`heads1.txt` は、`audit head activity 5 sha256:…` の1行）、そのバックアップ `backup-cut` の、ログの最後の8バイトを切った）。`whiteroom-db check` は、デーモンが開く前に、問題を示し、バックアップを変えない。デーモンを、そのバックアップの上で動かすと、切れた末尾を、バックアップから切って開け、`whiteroom doctor` は、`-heads` を渡さなければ、問題を示さない：

```text
$ whiteroom-db check -data backup-cut
engine: backup-cut/logdb/log/0000000000000001-0000000000000001.log at offset 130248: a torn tail, which Open would cut off
engine: backup-cut/logdb/head: head names sequence 5, but the log ends with sequence 4
2 problems found in backup-cut
$ whiteroom-db serve -data backup-cut -db /run/user/1000/whiteroom-copy
serving the data directory backup-cut on the sockets in /run/user/1000/whiteroom-copy (writer: user 1000; engine: core)
$ whiteroom doctor -db /run/user/1000/whiteroom-copy site
no problems found in /run/user/1000/whiteroom-copy
$ whiteroom doctor -db /run/user/1000/whiteroom-copy -heads heads1.txt site
audit: audit log "activity": the head kept outside the store is record 5, but the log ends with record 4 (event 7)
1 problem found in /run/user/1000/whiteroom-copy
$ whiteroom-db check -data backup-cut
no problems found in backup-cut
```

- 最後の `check` が通るのは、デーモンが、開くときに、`backup-cut` から、切れた末尾を切ったため（セグメントは、切った後の131,184バイトから、130,248バイトになった）。コミット5は、バックアップから無くなった。
- `backup1` は、チェックポイントが、最後のレコードより前にあるので、切れた末尾と、`head` のずれの、2行が並ぶ。デーモンを止めた直後のデータディレクトリ `data`（チェックポイントが、最後のレコードまで届く）のバックアップ `data-torn` の、ログの最後の8バイトを切ると、`check` の問題は、1行になる：`engine: data-torn/logdb/checkpoint: the log does not have sequence 5 at data-torn/logdb/log/0000000000000001-0000000000000001.log offset 130248`。
- ほかの傷（`backup1` のバックアップで）：ログの先頭に近い1バイトの書き換え（チェックポイントより前なので、デーモンは、そこを読まずに開ける）は、`engine: backup-old/logdb/log/0000000000000001-0000000000000001.log at offset 64: bad record CRC`。原本の1バイトの書き換えは、`original: files/02/026f…: the data has the hash sha256:1171…`（ハッシュは `…` と省いた）。どちらも、1行で、まとめは `1 problem found in <写し>`、終了コードは 1。

バックアップを、ステージングのデータディレクトリとして置き、もう1つのデーモンで開いて、ステージングのURLでビルドして、戻す（`staging.yaml` の `url` が、サイトのURLを上書きする。上記の「環境ごとの `url`」）：

```text
$ cp -a backup1 data-staging
$ cat staging.yaml
data: data-staging
db: /run/user/1000/whiteroom-staging
site: site
out: out-staging
cache: cache-staging
url: https://staging.example.com
$ whiteroom-db serve -config staging.yaml
serving the data directory data-staging on the sockets in /run/user/1000/whiteroom-staging (writer: user 1000; engine: core)
$ whiteroom doctor -config staging.yaml
no problems found in /run/user/1000/whiteroom-staging
$ whiteroom build -config staging.yaml
published release … in out-staging: 50 pages, 69 files, 5 warnings
$ grep -o '<link rel="canonical"[^>]*>' out/current/public/index.html out-staging/current/public/index.html
out/current/public/index.html:<link rel="canonical" href="https://example.com/">
out-staging/current/public/index.html:<link rel="canonical" href="https://staging.example.com/">
$ whiteroom build -config staging.yaml -url https://staging2.example.com
published release … in out-staging: 50 pages, 69 files, 5 warnings
$ whiteroom rollback out-staging
rolled back to release … in out-staging (was …)
whiteroom rollback: warning: a running whiteroom serve admin replaces this release in its next build; to keep it, roll back through the admin API, POST /api/releases/{name}/rollback, which stops the builds until they are resumed
```

- ビルドの警告（5件）は、標準エラーに出る（上の例では省いた。保存先からのビルドでは、テーマの行は `site/theme: no translation …` と、`SITE` を前に付けた形）。保存先のメディアの原本が1つ無くなったバックアップ（`data-d`）の上のデーモンでは、`doctor` は、次のように示して、1で終わる（ハッシュは `…` と省いた）：

```text
$ whiteroom-db serve -data data-d -db /run/user/1000/whiteroom-copy
serving the data directory data-d on the sockets in /run/user/1000/whiteroom-copy (writer: user 1000; engine: core)
$ whiteroom doctor -db /run/user/1000/whiteroom-copy site
original: sha256:026f…: files/02/026f…: not found (of the media med_01JBG3N6V3X6Z9C2E5G8J1K4M7)
1 problem found in /run/user/1000/whiteroom-copy
```

デーモンが止まっている間の、管理サーバー（サーバーは、止めずに、デーモンを止めて確かめた。`curl` のヘッダーは、状態の行のほかは省いた）。デーモンが戻れば、同じCookieで、続けて動く：

```text
$ curl -sS -b cookies.txt -H 'Origin: http://127.0.0.1:44159' -i http://127.0.0.1:44159/api/builds
HTTP/1.1 503 Service Unavailable
…
{"type":"about:blank","title":"Service Unavailable","status":503,"detail":"the server could not answer in time; try again later","code":"busy"}
```

```text
2026/11/16 21:11:44 the daemon of the store cannot be reached: /run/user/1000/whiteroom: cannot reach the daemon: dial unix /run/user/1000/whiteroom/reader.sock: connect: no such file or directory
```

（上は、そのときの、管理サーバーの標準エラー。1分に1行まで。どの要求も、デーモンを2秒待ってから、503で答える。）

ソケットで待ち受ける形（`-socket` と `-origin`。TCPのポートを使わない）。上の `whiteroom.yaml` と同じデーモンに繋ぎ、`socket.yaml` の `socket` は、管理用のユーザーだけが書けるディレクトリ（ここでは `/run/user/1000/whiteroom-admin/`。あらかじめ作る）に置いた。書き手の接続は1つなので、先のサーバーは、止めてある：

```text
$ cat socket.yaml
data: data
db: /run/user/1000/whiteroom
site: site
out: out-s
cache: cache-s
tmp: tmp-s
socket: /run/user/1000/whiteroom-admin/admin.sock
origin: http://localhost
$ whiteroom serve admin -config socket.yaml
serving admin of the store of /run/user/1000/whiteroom at http://localhost (listening on socket /run/user/1000/whiteroom-admin/admin.sock)
$ curl -sS --unix-socket /run/user/1000/whiteroom-admin/admin.sock -c cookies-s.txt -H 'Origin: http://localhost' -H 'Content-Type: application/json' --data-binary @login.json -w '\n' http://localhost/api/session
{"account":{"id":"usr_…","login":"admin","name":"Site Admin","email":"admin@example.com","role":"admin"},"session":{"authenticatedAt":"…","expiresAt":"…","idleTimeout":3600,"factors":["password"]}}
$ curl -sS --unix-socket /run/user/1000/whiteroom-admin/admin.sock -b cookies-s.txt -H 'Origin: http://localhost' -w '\n' http://localhost/api/builds
{"pending":false,"paused":false,"last":{…,"release":"…","changed":true,"pages":50,"files":69,…},"schedules":[]}
```

- 止めると（Ctrl-C）、ソケットファイルは消える。ソケットに繋いだ接続には、`X-Forwarded-For` が無いので、ログイン履歴のクライアントは、`::`（区別しないクライアント。9.6）になる。リバースプロキシが、`X-Forwarded-For` を付ける。

サーバーを止めた後に、管理者のパスワードを決め直す（デーモンは、動かしたまま。パスワードは、端末では、エコーなしで、2回打つ。この実行は、権限0600のファイルから、標準入力で渡した）。サーバーが動いている間は、書き手のロックを取れず、動かない：

```text
$ whiteroom account reset -config whiteroom.yaml admin < password2.txt
whiteroom account reset: /run/user/1000/whiteroom: another process is connected as the writer
whiteroom account reset: stop whiteroom serve admin on this store, and run the command again; if another administrator can log in, the admin API does without that: POST /api/accounts/{id}/reset
$ whiteroom account reset -config whiteroom.yaml admin < password2.txt
reset the password of admin (usr_…)
```

（上の1つ目が、サーバーが動いているときで、2つ目が、止めた後。）

バックアップから復元する（上の「戻す手順」）。管理サーバーと、デーモンを止めた後（デーモンの標準エラーのチェーンヘッド行は、`daemon.err` に残した）：

```text
$ mv data data.old
$ cp -a backup1 data
$ whiteroom-db serve -config whiteroom.yaml
serving the data directory data on the sockets in /run/user/1000/whiteroom (writer: user 1000; engine: core)
$ whiteroom doctor -config whiteroom.yaml -heads heads1.txt
no problems found in /run/user/1000/whiteroom
$ whiteroom doctor -config whiteroom.yaml -heads daemon.err
audit: audit log "activity": the head kept outside the store is record 7, but the log ends with record 4 (event 9)
1 problem found in /run/user/1000/whiteroom
```

- 2つ目の `doctor` には、バックアップの後に、デーモンが書き出した頭（`daemon.err`）を渡したので、問題になる（正しい動き：戻したハッシュチェーンは、その頭の記録を持たない）。戻した後の管理サーバーでは、バックアップの後に決めたパスワードでは、ログインできず（401）、バックアップのときのパスワードで、ログインできる。

デーモンの動かし方の誤りと、保守（`whiteroom-db`）：

```text
$ whiteroom-db init -config whiteroom.yaml
whiteroom-db init: data: not empty; a new data directory needs a missing or empty directory
$ whiteroom-db serve -config whiteroom.yaml
whiteroom-db serve: data/logdb: another process holds the writer lock
$ whiteroom-db gc -config whiteroom.yaml
whiteroom-db gc: data: the data directory is in use; stop whiteroom-db serve on it first
$ whiteroom-db check -config whiteroom.yaml
whiteroom-db check: data: the data directory is in use; stop whiteroom-db serve on it first
$ whiteroom-db compact -data data.old
compacted data.old
$ whiteroom-db gc -data data.old
collected garbage in data.old: 0 segments, 0 object files, 0 temporary files
```

- 上の `init` は、データディレクトリがあるとき。`serve` は、同じデータディレクトリを、別のデーモンが開いているとき（約2秒待って、失敗する）。`gc` と `check` は、デーモンが動いているとき（どちらも、約2秒待って、何も変えずに失敗する。`check` の行は、2026-11-24に動かして確かめた）。`compact` と `gc` は、デーモンを止めて動かし、ここでは、前のデータディレクトリ `data.old` に動かした。

ログイン履歴の古い記録を消す（2026-11-24。動かした日には、1年より古い記録が無いので、デーモンと管理サーバーを動かして、ログインを3回（1回は失敗）した後に、そのコミットマーカーの時刻を、エンジンのコンパクションの書き直しで、2年前に書き換えた。この例のための、捨てる道具で、リポジトリには無い。4回目のログインは、そのあとの、新しい記録）。デーモンを止めた後で：

```text
$ whiteroom-db compact -config whiteroom.yaml
compacted data
deleted the login records 1 to 3, from before 2025-11-24T02:42:01Z
$ whiteroom-db check -config whiteroom.yaml
no problems found in data
$ whiteroom-db serve -config whiteroom.yaml
serving the data directory data on the sockets in /run/user/1000/whiteroom (writer: user 1000; engine: core)
$ whiteroom doctor -config whiteroom.yaml
whiteroom doctor: note: audit log "login": the records before record 4 were deleted at 2026-11-24T02:42:03Z; the log is checked from record 4
no problems found in /run/user/1000/whiteroom
$ whiteroom-db compact -config whiteroom.yaml
compacted data
```

- 記録4（4回目のログイン）は、新しいので、残った。`doctor` は、告げること（上記の「`whiteroom doctor`」の「告げること」）を、標準エラーに出し、問題ではないので、まとめの行は `no problems found` で、終了コードは 0。2回目の `compact` は、落とすものが無い。時刻は、UTC。

ログイン履歴の記録が、書き換わったとき（2026-11-24。上の続きで、デーモンと管理サーバーを動かして、ログインを3回（記録5から7）した後に、止めて、記録5の `userAgent` の1文字を、エンジンのコンパクションの書き直しで書き換えた。この例のための、捨てる道具で、リポジトリには無い）。`doctor` は、記録6で、ハッシュチェーンが切れていると示す。デーモンは、`doctor` の間だけ動かし、`accept-break` と `check` の前に止めた。切れ目でない記録と、切れ目の無い、最初に読む記録と、無い記録は、断られ、記録6は、認められる：

```text
$ whiteroom-db serve -config whiteroom.yaml
serving the data directory data on the sockets in /run/user/1000/whiteroom (writer: user 1000; engine: core)
$ whiteroom doctor -config whiteroom.yaml
whiteroom doctor: note: audit log "login": the records before record 4 were deleted at 2026-11-24T02:42:03Z; the log is checked from record 4
audit: audit log "login": record 6 (event 27): prev is not the hash of record 5
1 problem found in /run/user/1000/whiteroom
$ whiteroom-db accept-break -config whiteroom.yaml -log login -record 5
whiteroom-db accept-break: record 5 follows record 4: there is no break to accept
$ whiteroom-db accept-break -config whiteroom.yaml -log login -record 4
whiteroom-db accept-break: record 4 has as its prev the hash that the chain start has of record 3: there is no break to accept
$ whiteroom-db accept-break -config whiteroom.yaml -log login -record 99
whiteroom-db accept-break: record 99 of the audit log login is not in the store
$ whiteroom-db accept-break -config whiteroom.yaml -log login -record 6
accepted the break at record 6 of the audit log login in data; whiteroom doctor checks the log again from it
$ whiteroom-db accept-break -config whiteroom.yaml -log login -record 6
whiteroom-db accept-break: the break at record 6 of the audit log login is already accepted
$ whiteroom-db check -config whiteroom.yaml
no problems found in data
$ whiteroom-db serve -config whiteroom.yaml
serving the data directory data on the sockets in /run/user/1000/whiteroom (writer: user 1000; engine: core)
$ whiteroom doctor -config whiteroom.yaml
whiteroom doctor: note: audit log "login": the records before record 4 were deleted at 2026-11-24T02:42:03Z; the log is checked from record 4
whiteroom doctor: note: audit log "login": the break at record 6 was accepted at 2026-11-24T02:42:10Z; the log is checked again from that record
no problems found in /run/user/1000/whiteroom
```

- 記録4は、削除の後に残った、最初の記録で、`prev` が、ハッシュチェーンの開始点のハッシュなので、切れ目が無く、記録5は、記録4に続くので、どちらも、認められない（最初に読む記録は、`prev` が合わなければ、切れ目として、認められる。案。#147 の計画への答え（2026-11-25）で決めた。記録4の行は、#147 で、コードの文に直した：例の流れは、動かし直していない。`cmd/whiteroom-db` の `TestAcceptBreakFirst` が、同じ文を確かめる）。デーモンが開いているときの `accept-break` は、約2秒待って、`whiteroom-db accept-break: data: the data directory is in use; stop whiteroom-db serve on it first` で、1で終わる。`-record` を書かないと、`whiteroom-db accept-break: no record: give -record N, the number that whiteroom doctor reports` と、使い方を、標準エラーに示して、2で終わる。`whiteroom doctor` は、承認済みの断絶を、問題でなく、告げ（終了コードは 0）、2つの告げることは、上から、ハッシュチェーンの開始点、承認済みの断絶の順。

壊れたデータディレクトリを直す（2026-11-25。この節の流れ（`whiteroom-db init`・`serve`・`whiteroom init`）で作ったデータディレクトリの、デーモンを止めた後で、最初のセグメントの、最初のレコードの本体の1バイトを書き換えた。`whiteroom init` は、コミットを3つしか作らないので、セグメントは1つで、チェックポイントは、最後のレコードまで届いている。1バイトを書き換えた道具は、この例のための、捨てる道具で、リポジトリには無い。実行ファイルを `go build` して動かした行で、パスと設定ファイルの名前は、例のものに替えた）：

```text
$ whiteroom-db check -config whiteroom.yaml
engine: data/logdb/log/0000000000000001-0000000000000001.log at offset 64: bad record CRC
1 problem found in data
$ whiteroom-db repair -config whiteroom.yaml
drop: engine: data/logdb/log/0000000000000001-0000000000000001.log at offset 64: bad record CRC (sequence 1, events 1 to 2)
hole: audit log "activity": record 1; recorded in the table chains
1 thing to repair in data; whiteroom-db repair -apply -keep DIR repairs it
$ whiteroom-db repair -config whiteroom.yaml -apply
whiteroom-db repair: no copy of logdb/: give -keep DIR, the directory for it, with -apply
Usage: whiteroom-db repair [flags]
…
$ whiteroom-db repair -config whiteroom.yaml -apply -keep keep
kept the files of data/logdb in keep/logdb
drop: engine: data/logdb/log/0000000000000001-0000000000000001.log at offset 64: bad record CRC (sequence 1, events 1 to 2)
hole: audit log "activity": record 1; recorded in the table chains
repaired data: generation 2, sequence 3
$ whiteroom-db check -config whiteroom.yaml
no problems found in data
$ whiteroom-db repair -config whiteroom.yaml -apply -keep keep2
nothing to repair in data
$ whiteroom-db check -data kept
engine: kept/logdb/log/0000000000000001-0000000000000001.log at offset 64: bad record CRC
1 problem found in kept
```

- 1つ目の傷は、チェックポイントが覆う、最初のレコード（アクティビティログの記録1。`store.create`）で、デーモンは、この保存先を、開ける（`compact` は、同じ傷で失敗する。3.5の「復旧」）。チェックポイントが、その後の状態を持つので、`-truncate` は、要らない。修復は、記録1を、穴として記した：`whiteroom doctor` は、記録2から、ハッシュチェーンを確かめ直す。2回目の `-apply` は、直すものが無いので、バックアップも取らず、`keep2` も作らない。最後の `kept` は、`keep/logdb` と、データディレクトリの `files/` を、`cp -a` で、1つのディレクトリにしたもので、傷を、もう1度示す（直す前の `logdb/` が、`keep/logdb` に、そのまま残っている）。例の行は、一部を、省いた。

直した保存先の上で、デーモンを動かして（デーモンの行は、載せない）、`whiteroom doctor`（時刻は、UTC）：

```text
$ whiteroom doctor -config whiteroom.yaml
whiteroom doctor: note: audit log "activity": record 1 was lost and dropped by whiteroom-db repair at 2026-11-24T20:29:22Z; the log is checked again from record 2
no problems found in /run/user/1000/whiteroom
```

もう1つの傷：別のデータディレクトリの、最後のレコードの1バイトを、デーモンを止めた後に書き換えた（チェックポイントが、最後のレコードまで届いているので、`Open` は、チェックポイントが、ログと組にならないと拒み、`check` の問題は、1つ）。穴は、アクティビティログの終わりにあり、`doctor` は、終わりの穴を告げる：

```text
$ whiteroom-db check -config whiteroom.yaml
engine: data/logdb/checkpoint: the log does not have sequence 3 at data/logdb/log/0000000000000001-0000000000000001.log offset 1272
1 problem found in data
$ whiteroom-db repair -config whiteroom.yaml
drop: engine: data/logdb/log/0000000000000001-0000000000000001.log at offset 1272: bad record CRC (sequence 3, events 5 to 6)
hole: audit log "activity": record 3; recorded in the table chains
1 thing to repair in data; whiteroom-db repair -apply -keep DIR repairs it
$ whiteroom-db repair -config whiteroom.yaml -apply -keep keep
kept the files of data/logdb in keep/logdb
drop: engine: data/logdb/log/0000000000000001-0000000000000001.log at offset 1272: bad record CRC (sequence 3, events 5 to 6)
hole: audit log "activity": record 3; recorded in the table chains
repaired data: generation 2, sequence 3
$ whiteroom doctor -config whiteroom.yaml
whiteroom doctor: note: audit log "activity": record 3 was lost and dropped by whiteroom-db repair at 2026-11-24T20:29:22Z; the log ends with record 2
no problems found in /run/user/1000/whiteroom
```

- 2つ目では、`doctor` の前に、デーモンを、直したデータディレクトリで動かした。書き手が、続けてコミットすると、記録3の次の記録の `prev` が、失った記録のハッシュなので、この穴は、途中の穴になり、通り続ける（7.4の「修復が記した穴」。`internal/store` の `TestRepairHoleAtTheEnd`）。どちらの例も、`whiteroom-db check` は、直した後、何も示さなかった（デーモンを止めた後に確かめた）。

修復が落としたオブジェクトと、無い原本を、バックアップから復元する（2026-11-30。実行ファイルを `go build` して動かした行で、パスと設定ファイルの名前は、例のものに替え、ハッシュは、先頭の4桁を残し（`audit head` の行の `sha256:…` は、上の例と同じに、全部を省き）、リリースの名前は、`…` と省いた。上の流れ（`whiteroom-db init`・`serve`・`whiteroom init` で、サンプルサイトをインポート、`whiteroom backup` で、バックアップ `backup1` を取った。`whiteroom.yaml` と `copy.yaml` は、上と同じ形）で作ったデータディレクトリの、デーモンを止めた後に、ログの最後のレコード（インポートのコミット）の中の、用語の文書のオブジェクトの1バイトを書き換え、`files/` の原本を1つ消した。1バイトを書き換えた道具は、この例のための、捨てる道具で、リポジトリには無い）。傷は、チェックポイントが覆うレコードにあり、`check` の問題は、1つ。修復が落とすのは、読めないレコードと、ハッシュの合わないオブジェクト1つで（ほかのオブジェクトは残る）、インポートの記録（アクティビティログの記録3）の穴を記す：

```text
$ whiteroom-db check -config whiteroom.yaml
engine: data/logdb/checkpoint: the log does not have sequence 3 at data/logdb/log/0000000000000001-0000000000000001.log offset 1280
1 problem found in data
$ whiteroom-db repair -config whiteroom.yaml -apply -keep keep
kept the files of data/logdb in keep/logdb
drop: engine: data/logdb/log/0000000000000001-0000000000000001.log at offset 1280: bad record CRC (sequence 3, events 5 to 6)
drop: object c6b1…: data/logdb/log/0000000000000001-0000000000000001.log at offset 15049: the data has the hash 95e0…
hole: audit log "activity": record 3; recorded in the table chains
repaired data: generation 2, sequence 3
$ whiteroom-db check -config whiteroom.yaml
no problems found in data
```

直した保存先の上で、デーモンを動かして（デーモンの行は、載せない）、`whiteroom doctor` と、保存先からのビルド（`whiteroom.yaml` に `db` があるので、保存先からビルドする）。`doctor` は、`site`（設定ファイルの `site`）があるので、サイトも確かめようとして、用語の文書を読めず、標準エラーの最後の行で終わり、まとめの行を示さない（1で終わる。上記の「確かめを動かせなかったとき」）。ビルドも、同じ文書で、1で終わり、出力先もキャッシュも、作らない：

```text
$ whiteroom doctor -config whiteroom.yaml
index: the rows that the documents give cannot be computed: documents "term\x00trm_01JB9A00000000000000000001": the object sha256:c6b1… is missing
history: history term trm_01JB9A00000000000000000001 version 36: the object sha256:c6b1… is missing
original: sha256:43f8…: files/43/43f8…: not found (of the media med_01JBG3N6X5Z8C1E4G7J0K3N6Q9)
whiteroom doctor: note: audit log "activity": record 3 was lost and dropped by whiteroom-db repair at 2026-11-29T17:24:50Z; the log ends with record 2
whiteroom doctor: documents "term\x00trm_01JB9A00000000000000000001": the object sha256:c6b1… is missing
$ whiteroom build -config whiteroom.yaml
whiteroom build: documents "term\x00trm_01JB9A00000000000000000001": the object sha256:c6b1… is missing
```

バックアップは2つ：`backup2` は、修復の後に取ったバックアップ（傷んだ保存先のバックアップなので、失ったものを持たない）で、`backup1` は、傷の前に取ったバックアップ。それぞれ、バックアップの上で、別のソケットディレクトリのデーモンを動かし（`copy2.yaml` と `copy.yaml` は、上の `copy.yaml` と同じ形で、`data` と `db` だけが違う。ビルドを確かめるために、`copy.yaml` には、`out: out-copy`・`cache: cache-copy`・`tmp: tmp-copy` を足した）、`whiteroom recover` を動かす。`backup2` からは、何も戻せず、残る数を言って、1で終わる（原本の行が、オブジェクトの行より先に出る）。`backup1` からは、戻せて、0で終わる。2回目は、何も書かない。戻した後の `doctor` は、何も示さない（記録3の穴の後に、`whiteroom recover` の記録 `store.recover` が、記録4として足されたので、記録4から、確かめ直す。戻す前は、`the log ends with record 2`）。ビルドは、バックアップの上のデーモンから（`copy.yaml` の、別の `out` と `cache` で）作ったリリースと、同じ名前のリリースを作る（名前は、`…` と省いた。ビルドの警告（5件）は、標準エラーに出る。上の例と同じなので、省いた。`doctor` の告げることの時刻は、UTC）：

```text
$ whiteroom backup -config whiteroom.yaml backup2
backed up the store of /run/user/1000/whiteroom to backup2
audit head activity 3 sha256:…
$ whiteroom-db check -config copy2.yaml
no problems found in backup2
$ whiteroom-db serve -config copy2.yaml
serving the data directory backup2 on the sockets in /run/user/1000/whiteroom-copy2 (writer: user 1000; engine: core)
$ whiteroom recover -config whiteroom.yaml -from /run/user/1000/whiteroom-copy2
lost: original sha256:43f8… (media med_01JBG3N6X5Z8C1E4G7J0K3N6Q9 version 46): the copy does not have it
lost: object sha256:c6b1… (history term trm_01JB9A00000000000000000001 version 36, and 1 more): the copy does not have it
recovered 0 objects and 0 originals in /run/user/1000/whiteroom from /run/user/1000/whiteroom-copy2; 2 things are still lost: whiteroom doctor reports them
$ whiteroom-db check -config copy.yaml
no problems found in backup1
$ whiteroom-db serve -config copy.yaml
serving the data directory backup1 on the sockets in /run/user/1000/whiteroom-copy (writer: user 1000; engine: core)
$ whiteroom recover -config whiteroom.yaml -from /run/user/1000/whiteroom-copy
recovered: original sha256:43f8… (media med_01JBG3N6X5Z8C1E4G7J0K3N6Q9 version 46)
recovered: object sha256:c6b1… (history term trm_01JB9A00000000000000000001 version 36, and 1 more)
recovered 1 object and 1 original in /run/user/1000/whiteroom from /run/user/1000/whiteroom-copy
$ whiteroom recover -config whiteroom.yaml -from /run/user/1000/whiteroom-copy
nothing to recover in /run/user/1000/whiteroom
$ whiteroom doctor -config whiteroom.yaml
whiteroom doctor: note: audit log "activity": record 3 was lost and dropped by whiteroom-db repair at 2026-11-29T17:24:50Z; the log is checked again from record 4
no problems found in /run/user/1000/whiteroom
$ whiteroom build -config whiteroom.yaml
published release … in out: 50 pages, 69 files, 5 warnings
$ whiteroom build -config copy.yaml
published release … in out-copy: 50 pages, 69 files, 5 warnings
```

断るもの：`-from` が無いと、使い方を示して、2で終わる（使い方の文は、省いた）。動いていないデーモンを `-from` に渡すと、約2秒待って、1で終わる。保存先そのものを `-from` に渡すと、すぐに、1で終わる。最後は、`whiteroom serve admin` が書き手として繋いでいる間で、約2秒待った後に、2行を示して、1で終わる：

```text
$ whiteroom recover -config whiteroom.yaml
whiteroom recover: no copy: give -from DIR, the directory of the sockets of a daemon on a copy of the data directory
Usage: whiteroom recover [flags] -from DIR
…
$ whiteroom recover -config whiteroom.yaml -from /run/user/1000/whiteroom-none
whiteroom recover: /run/user/1000/whiteroom-none: cannot reach the daemon: dial unix /run/user/1000/whiteroom-none/reader.sock: connect: no such file or directory
$ whiteroom recover -config whiteroom.yaml -from /run/user/1000/whiteroom
whiteroom recover: the copy is the store itself: both are in the same data directory
$ whiteroom serve admin -config whiteroom.yaml -addr 127.0.0.1:0 -out out-admin -cache cache-admin
serving admin of the store of /run/user/1000/whiteroom at http://127.0.0.1:40297 (listening on 127.0.0.1:40297)
$ whiteroom recover -config whiteroom.yaml -from /run/user/1000/whiteroom-copy
whiteroom recover: /run/user/1000/whiteroom: another process is connected as the writer
whiteroom recover: stop whiteroom serve admin on this store, and run the command again
```

バックアップにもないものを認める（2026-11-30。実行ファイルを `go build` して動かした行で、パスと設定ファイルの名前は、例のものに替え、ハッシュは、先頭の4桁を残し、リリースの名前は、`…` と省いた。上の流れ（`whiteroom-db init`・`serve`・`whiteroom init` で、サンプルサイトをインポート、`whiteroom build` でリリースを作り、`whiteroom backup` で、バックアップ `backup1` を取った。`whiteroom.yaml` と `copy.yaml` は、上と同じ形）で作った後に、動いているデーモンに、書き手として繋いで、バックアップの後の保存を、1つのコミットで書いた：ターム（`trm_01JB9A…`）の新しい版と、エントリー（`ent_01JB8W2N5K…`）の新しいリビジョンと、それを公開する、エントリーの新しい版。インポートの記録3の次の、記録4に入り、バックアップには無い。デーモンを止めた後に、ログの中の、その3つのオブジェクトの1バイトずつを書き換えた。書き込みの道具と、1バイトを書き換えた道具は、この例のための、捨てる道具で、リポジトリには無い）。傷は、チェックポイントが覆うレコードにあり、`check` の問題は、1つ。修復が落とすのは、読めないレコードと、ハッシュの合わないオブジェクト3つで、そのコミットの記録（アクティビティログの記録4）の穴を記す：

```text
$ whiteroom-db check -config whiteroom.yaml
engine: data/logdb/checkpoint: the log does not have sequence 4 at data/logdb/log/0000000000000001-0000000000000001.log offset 129208
1 problem found in data
$ whiteroom-db repair -config whiteroom.yaml -apply -keep keep
kept the files of data/logdb in keep/logdb
drop: engine: data/logdb/log/0000000000000001-0000000000000001.log at offset 129208: bad record CRC (sequence 4, events 7 to 8)
drop: object 7d8e…: data/logdb/log/0000000000000001-0000000000000001.log at offset 129543: the data has the hash 0ccc…
drop: object 8147…: data/logdb/log/0000000000000001-0000000000000001.log at offset 129262: the data has the hash 5bdc…
drop: object db31…: data/logdb/log/0000000000000001-0000000000000001.log at offset 130648: the data has the hash 0b11…
hole: audit log "activity": record 4; recorded in the table chains
repaired data: generation 2, sequence 4
$ whiteroom-db check -config whiteroom.yaml
no problems found in data
```

直した保存先の上で、デーモンを動かして（デーモンの行は、載せない）、`whiteroom doctor` と、保存先からのビルド（`whiteroom.yaml` に `db` があるので、保存先からビルドする）。`doctor` は、`index` と `history` の問題と、修復が記した穴の告げることを示し、`site`（設定ファイルの `site`）も確かめようとして、エントリーを読めず、標準エラーの最後の行で終わり、まとめの行を示さない（1で終わる）。ビルドも、同じ文書で、1で終わる（ビルドの警告は、標準エラーに出る。上の例と同じなので、省いた。`doctor` の告げることの時刻は、UTC）：

```text
$ whiteroom doctor -config whiteroom.yaml
index: the rows that the documents give cannot be computed: documents "entry\x00ent_01JB8W2N5KD3F6H9J1M4P7R2T5": the object sha256:db31… is missing
history: history entry ent_01JB8W2N5KD3F6H9J1M4P7R2T5 version 61: the object sha256:db31… is missing
history: history term trm_01JB9A00000000000000000001 version 60: the object sha256:8147… is missing
history: revisions rev_01JE0000000000000000000071: the object sha256:7d8e… is missing
whiteroom doctor: note: audit log "activity": record 4 was lost and dropped by whiteroom-db repair at 2026-11-30T09:41:09Z; the log ends with record 3
whiteroom doctor: documents "entry\x00ent_01JB8W2N5KD3F6H9J1M4P7R2T5": the object sha256:db31… is missing
$ whiteroom build -config whiteroom.yaml
whiteroom build: documents "entry\x00ent_01JB8W2N5KD3F6H9J1M4P7R2T5": the object sha256:db31… is missing
```

バックアップは `backup1`（傷の前に取ったバックアップ）で、バックアップの上のデーモンを、別のソケットディレクトリで動かす（`copy.yaml` は、`data` と `db`（と `out`・`cache`・`tmp`）が、`whiteroom.yaml` と違う）。3つとも、バックアップの後に保存したので、バックアップに無く、`whiteroom recover` は、何も戻せず、残る数を言って、1で終わる：

```text
$ whiteroom-db check -config copy.yaml
no problems found in backup1
$ whiteroom-db serve -config copy.yaml
serving the data directory backup1 on the sockets in /run/user/1000/whiteroom-copy (writer: user 1000; engine: core)
$ whiteroom recover -config whiteroom.yaml -from /run/user/1000/whiteroom-copy
lost: object sha256:7d8e… (revisions rev_01JE0000000000000000000071): the copy does not have it
lost: object sha256:8147… (history term trm_01JB9A00000000000000000001 version 60, and 1 more): the copy does not have it
lost: object sha256:db31… (history entry ent_01JB8W2N5KD3F6H9J1M4P7R2T5 version 61, and 1 more): the copy does not have it
recovered 0 objects and 0 originals in /run/user/1000/whiteroom from /run/user/1000/whiteroom-copy; 3 things are still lost: whiteroom doctor reports them
```

`whiteroom serve admin` を動かしたまま（保存先の起動のビルドは、現在のバージョンを読めず失敗するが、結果は標準出力に出ない。管理 API の `GET /api/builds` で読める。`serve admin` の行の待ち受けは、実際のポート）、`whiteroom accept-loss`（`-apply` なし）は、読み手として繋ぐので、動いて、何も書かず、することを示して、0で終わる。エントリーは、現在のバージョン（61）を失い、前の版（2）に戻り、最後のリビジョンも失ったので、読める最も新しいリビジョンのバックアップを足す。タームは、前の版（36）に戻る。3つのオブジェクトの、すべてに、印を付ける（バージョン番号は、保存先の全体の通し番号）。`-apply` は、書き手のロックで、約2秒の後に、2行を示して、1で終わる：

```text
$ whiteroom serve admin -config whiteroom.yaml -addr 127.0.0.1:0 -out out-admin -cache cache-admin
serving admin of the store of /run/user/1000/whiteroom at http://127.0.0.1:35707 (listening on 127.0.0.1:35707)
$ whiteroom accept-loss -config whiteroom.yaml
revert: entry ent_01JB8W2N5KD3F6H9J1M4P7R2T5: version 61 is lost; version 2 is saved again
copy: entry ent_01JB8W2N5KD3F6H9J1M4P7R2T5: the last revision rev_01JE0000000000000000000071 is lost; revision rev_01JB8X9Y3ZE5G8K1N4Q7S2V6W9 is saved again
revert: term trm_01JB9A00000000000000000001: version 60 is lost; version 36 is saved again
mark: object sha256:7d8e… (revisions rev_01JE0000000000000000000071)
mark: object sha256:8147… (history term trm_01JB9A00000000000000000001 version 60, and 1 more)
mark: object sha256:db31… (history entry ent_01JB8W2N5KD3F6H9J1M4P7R2T5 version 61, and 1 more)
6 things to accept in /run/user/1000/whiteroom; whiteroom accept-loss -apply accepts them
$ whiteroom accept-loss -config whiteroom.yaml -apply
whiteroom accept-loss: /run/user/1000/whiteroom: another process is connected as the writer
whiteroom accept-loss: stop whiteroom serve admin on this store, and run the command again
```

サーバーを止めて（PID で止めた）、`-apply`：戻す版と、写すリビジョンを足し（足した版とリビジョンの番号が、行の終わりに付く）、3つの印を書いて、0で終わる。2回目は、何も書かず、`nothing to accept` で終わる。`whiteroom recover` も、何も戻すものが無い（印のあるものは、バックアップに無くても、示さない）。`whiteroom doctor` は、問題を示さず、0で終わり、認めた欠けの数を、告げることに示す（記録4の穴の後に、`whiteroom serve admin` の起動のビルド（失敗）の記録5と、このコマンドの記録6〜8（`store.revert` 2件と `store.acceptLoss` 1件）が足されたので、記録5から、確かめ直す）。ビルドは、傷の前に作ったものと、同じ名前のリリースを作る（名前は、`…` と省いた。ビルドの警告（5件）は、標準エラーに出る。上の例と同じなので、省いた）：

```text
$ whiteroom accept-loss -config whiteroom.yaml -apply
revert: entry ent_01JB8W2N5KD3F6H9J1M4P7R2T5: version 61 is lost; version 2 is saved again as version 62
copy: entry ent_01JB8W2N5KD3F6H9J1M4P7R2T5: the last revision rev_01JE0000000000000000000071 is lost; revision rev_01JB8X9Y3ZE5G8K1N4Q7S2V6W9 is saved again as revision rev_01M8NX8W2XFV8GNR0JCNQ3D226
revert: term trm_01JB9A00000000000000000001: version 60 is lost; version 36 is saved again as version 63
mark: object sha256:7d8e… (revisions rev_01JE0000000000000000000071)
mark: object sha256:8147… (history term trm_01JB9A00000000000000000001 version 60, and 1 more)
mark: object sha256:db31… (history entry ent_01JB8W2N5KD3F6H9J1M4P7R2T5 version 61, and 1 more)
accepted 6 things in /run/user/1000/whiteroom
$ whiteroom accept-loss -config whiteroom.yaml -apply
nothing to accept in /run/user/1000/whiteroom
$ whiteroom recover -config whiteroom.yaml -from /run/user/1000/whiteroom-copy
nothing to recover in /run/user/1000/whiteroom
$ whiteroom doctor -config whiteroom.yaml
whiteroom doctor: note: audit log "activity": record 4 was lost and dropped by whiteroom-db repair at 2026-11-30T09:41:09Z; the log is checked again from record 5
whiteroom doctor: note: 3 objects and 0 originals that rows point at are lost, and whiteroom accept-loss has accepted the loss
no problems found in /run/user/1000/whiteroom
$ whiteroom build -config whiteroom.yaml
published release … in out: 50 pages, 69 files, 5 warnings
```

`files/` が空になったとき（ボリュームが付いていないなど。例は、デーモンを動かしたまま、`files/` の中身を、別の場所へ移した）：今のメディア（6つ）の原本が、すべて無いので、`-apply` なしも、`-apply` も、何も書かず、断って、1で終わる。`-all-originals-lost` を付けると、進む（`-apply` なしなので、示すだけ。6つのメディアを消し、6つの原本に印を付けるので、12の行が出る。ここでは、行の一部を `…` と省いた）。`files/` の中身を戻すと、認めるものは無い：

```text
$ whiteroom accept-loss -config whiteroom.yaml
whiteroom accept-loss: every original that the current media point at is lost (6 originals)
whiteroom accept-loss: check that files/ in the data directory has the originals (a volume that is not mounted, for one); give -all-originals-lost if they are lost
$ whiteroom accept-loss -config whiteroom.yaml -apply
whiteroom accept-loss: every original that the current media point at is lost (6 originals)
whiteroom accept-loss: check that files/ in the data directory has the originals (a volume that is not mounted, for one); give -all-originals-lost if they are lost
$ whiteroom accept-loss -config whiteroom.yaml -all-originals-lost
delete: media med_01JB8Z3K5QH2V6T9C4R7Y1E8B5: the original sha256:685d… is lost, and no earlier version can be saved again
…
mark: original sha256:026f… (media med_01JBG3N6V3X6Z9C2E5G8J1K4M7 version 44)
…
12 things to accept in /run/user/1000/whiteroom; whiteroom accept-loss -apply accepts them
$ whiteroom accept-loss -config whiteroom.yaml
nothing to accept in /run/user/1000/whiteroom
```

デーモンに届かないとき（2秒待って、1で終わる）と、保存先が新しくないとき：

```text
$ whiteroom serve admin -config whiteroom.yaml
whiteroom serve admin: /run/user/1000/whiteroom: cannot reach the daemon: dial unix /run/user/1000/whiteroom/writer.sock: connect: no such file or directory
$ whiteroom init -config whiteroom.yaml -login admin -name A -email a@example.com < password2.txt
whiteroom init: the store of /run/user/1000/whiteroom has accounts: init is for a new store
```

（2つ目は、デーモンが動いているとき。）

デーモンが、接続を受けて、30秒、何も答えないとき（止められたプロセスなど。30〜31秒の後、1で終わる。2026-11-18に、答えない偽のデーモンで動かした行で、引数とパスだけ、例のものに替えた）：

```text
$ whiteroom serve admin -config whiteroom.yaml
whiteroom serve admin: /run/user/1000/whiteroom: cannot reach the daemon: the daemon has sent nothing for 30s
$ whiteroom doctor -config whiteroom.yaml
open: /run/user/1000/whiteroom: cannot reach the daemon: the daemon has sent nothing for 30s
1 problem found in /run/user/1000/whiteroom
```

### 9.5 内蔵サーバー（案）

公開用の内蔵サーバー（9.2。決定済み。9.1）を、`internal/serve` に作った。`whiteroom serve public`（9.4）が動かし、ビルドが出力先に公開したリリース（4.3）を、そのリリースの `server.json`（6.6.6）の、リダイレクト・404のページ・ディレクトリのインデックスのとおりに配信する。この節の規則は、「決定済み」と書いたもの（9.1）のほかは、どれも仮に決めたもの（案）。

**配信するもの**

- `<出力先>/current` の指すリリースの、公開ディレクトリ（`releases/<名前>/public/`。4.3の「出力先」）のファイルを、サイトのURLのパス（`server.json` の `base`）の下で配信する。
- `current` は、リクエストのたびに読む。指すリリースが変われば、そのリリースの `server.json` を読む（同じリリースのあいだは、読んだものを使う）。そのため、ビルドが `current` を切り替えると（4.3の「リリースと切り替え」）、起動し直さなくても、次のリクエストから、新しいリリースを、その `server.json` で（リダイレクト・404のページ・サイトのURLのパスも新しくして）配信する。1つのリクエストには、1つのリリースで答える。`current` は、たどらずに自分で読み（`readlink(2)`）、そのリリースのファイルは、`current` を通らずに、`releases/<名前>/` から開く（Goの `os.Root`）。そのため、アトミックな切り替えにも、どのリクエストも、前のリリースか新しいリリースで答え、切り替えのために404や503を返すことは無い（4.3の「アトミックな切り替え」）。Nginxでは、読み込み直しが要る（6.6.6・6.12の113）。
- `server.json` は、読んだときに、ビルドが書く形かを確かめる（知らない項目、正規形でない `base`・`from`（6.6.6）、301と302でない `status`、空の `index` などは不可）。正しくなければ、そのリリースへのリクエストに、500を返す。

**応答の順**

リクエストには、次の順に答える（どれかで答えたら、そこで終わる）。

1. ヘッダー：どの応答にも、下記の「ヘッダー」の2つを付ける（転送・404・エラーにも）。
2. メソッド：GETとHEADだけに答える。ほかのメソッドには、405（`Allow: GET, HEAD`。本文は `405 method not allowed`）を返す。フォームの送り先（`/_forms/<フォームのID>`。6.6.5・8.2）へのPOSTも、お問い合わせの処理（8章）ができるまでは、405になる（6.12の86）。
3. リリース：`current` の指すリリース（上記）。公開中のリリースが無ければ、503（`503 service unavailable`）を返す。`current` がリリースを指さないときと、`server.json` を読めないか、正しくないときは、500（`500 internal server error`）を返す。どちらも記録する（下記の「エラーの記録」）。
4. サイトのパス：リクエストのパス（送られたままの、パーセントエンコードした形）を `/` で区切り、サイトのURLのパス（`base`）の区切りと、1つずつ、パーセントデコードして比べる（下記の「サイトのURLのパス」）。
   - 一致しなければ、サイトの外として、ただの404（本文は `404 page not found`）を返し、サイトの404のページは返さない（`/blog` のサイトでは、`/`・`/blogx/`・`/Blog/` など）。
   - サイトのURLのパスそのもの（末尾の `/` の無い `/blog`）には、`/` を付けたパスへの301を返す（クエリは残す）。NginxとApacheと同じく、`/blog?p=123` は、まず `/blog/?p=123` へ転送する（6.6.6の「NginxとApacheでの照合」の末尾の `/`）。
   - その下のパスでは、サイトのURLのパスの後ろ（`/blog/about/` では `/about/`）を、`from` の正規形（6.6.6）にして、5〜7で使う。サイトのURLにパスが無ければ、リクエストのパスのすべてを、正規形にする。
5. リダイレクト：サイトのURLからのパスに、クエリがあれば `?` とクエリを続けたものを、`server.json` の `redirects` と照合する（下記の「リダイレクトの照合」）。一致すれば、その `to` を `Location` に、その `status`（301か302）をステータスにして、本文の無い応答を返す。リクエストのクエリは付けない（6.12の55）。ファイルより先に照合するので、`/` にページがあっても、`/?p=123` は転送する（クエリの無い `from` は、出力するパスと重ならない。6.6.8の「出力パスの重複」）。
6. ファイル：パスの区切りを戻して、公開ディレクトリのファイルの名前にする（公開ディレクトリを開けなければ、500を返す）。
   - `/` で終わるパスには、そのディレクトリの、`server.json` の `index` の名前（`index.html`、次に `index.xml`。6.6.6）のうち、最初にあるふつうのファイルを返す。インデックスの無いディレクトリは、ファイルが無いものとする（ディレクトリの一覧は返さない）。
   - ほかのパスには、その名前のファイルを返す。ディレクトリなら、`/` を付けたパスへの301を返す（クエリは残す。6.6.8の「末尾の `/`」）。
   - ファイルには、`Content-Type`（下記）・`Content-Length`・`Last-Modified`（ファイルの更新日時）を付け、範囲のリクエスト（`Range`。206）と、条件付きのリクエスト（`If-Modified-Since` の304など）にも答える。`ETag` と `Cache-Control` は、まだ付けず、圧縮（`Content-Encoding`）もしない（6.12の122）。
7. 404：ファイルが無ければ、`server.json` の `notFound` のうち、`prefix` がパスの先頭に一致する最初のもの（長いものから並ぶ。6.6.6）の `page`（言語ごとの404のページ。6.6.8）を、ステータス404で返す。一致するものが無いか、そのページのファイルが無ければ、ただの404を返す。

- リダイレクト先：4と6の転送の `Location` は、送られたままのパスに、`/` と、あればクエリを続けたもので、スキームとホストは付けない（NginxとApacheは付ける。6.6.6）。5の `Location` は、`server.json` の `to` のまま（サイトの中の行き先は、サイトのURLのパスを付けたパス）。
- HEADには、GETと同じヘッダーを、本文なしで返す。

**サイトのURLのパス**

- 区切りごとに戻して比べるのは、`server.json` の `base` が `from` の正規形で、`(`・`)`・`'` をそのまま持つ（`https://example.com/a(b)` のサイトでは `/a(b)`）が、レンダリングするリンクとリダイレクト先では、これらをエンコードする（`/a%28b%29/about/`。6.5.2）ため。正規形では、`%28` と `(` は違う（6.6.6）ので、文字列のまま比べると、このサイトのリンクが、どれも404になる。区切りごとに戻して比べれば、`/a%28b%29/` と `/a(b)/` は、どちらもこのサイトになる。
- 区切りごとなので、エンコードした `/`（`%2F`）は、区切りにならない（`https://example.com/a%2Fb` のサイトに、`/a/b/` は一致しない）。大文字と小文字は区別する（`/Blog/` は、`/blog` のサイトの外）。

**リダイレクトの照合**

- 6.6.6の「照合」のとおりに、リクエストのパスとクエリを正規形にして比べる（一致するものが複数あれば、パラメーターの多いものを、同じ数なら `from` の文字列の順で先のものを使う）。NginxとApacheは、パスを戻してから比べ、クエリを、ブラウザーが送る形とだけ比べる（6.6.6の「NginxとApacheでの照合」）ので、次のリクエストでは、答えが違う（6.12の112）。
  - `/a+b/`：`/a%2Bb/` と `/a+b/` からのリダイレクトがあれば、`/a+b/` からのものになる（`+` と `%2B` は違う）。NginxとApacheは、戻すと同じになるので、`/a%2Bb/` からのものにする。
  - `/%24var`：`/$var/` からのリダイレクトに一致しない（`%24` と `$` は違う）。NginxとApacheは、一致させる。
  - `/?q=%e6%96%b0`（16進の小文字）：`/?q=新` からのリダイレクトに一致する。NginxとApacheは、`q=%E6%96%B0` にだけ一致させる。
  - NginxとApacheの設定に書かないリダイレクト（`/a%2Fb/`・`/a%01b/`・`/a//b/`・`/%FF/`・`/.htaccess?x=1` からのものなど。6.6.6の「書かないもの」）も、`server.json` にあるので、転送する。
- 速さ：1つのリクエストで比べるのは、そのパスの、クエリの無いものと、リクエストのパラメーターで引いたものだけなので、1つのパスに何万ものリダイレクト（取り込んだサイトの `/?p=123` の形のもの。6.10.4）があっても、遅くならない（6.12の113のNginxとApacheと違う）。

**配信しないもの**

- 隠しファイルなど：戻した区切りが、`.` で始まるもの（`.htaccess`・`.git`。`.`・`..` も）、空のもの（`//x`）、`/` を含むもの（`%2F`）、制御文字を含むもの（`%00` など）、UTF-8として正しくないもの（`%FF`）、255バイトを超えるもの（6.6.8の区切りの上限）のパスは、ファイルを探さずに、ファイルが無いもの（7の404）とする。パスの `.`・`..` を解決してから探すことはしない（`/a/../b` も404）。ビルドは、`.htaccess`（Apacheのためのもの。6.6.6）のほかに、こうした名前のファイルを出力しない（5.4.1・5.4.7・6.6.2・6.6.8）。
- 公開ディレクトリの外：公開ディレクトリの外のもの（リリースの直下の `server.json`・`nginx.conf` など）は返さない。公開ディレクトリの中のシンボリックリンクは、中を指すものだけをたどる。外を指すもの（絶対パスのものも）、ループしたもの、読めないもの（権限の無いものなど）は、返さずに500にして、記録する。名前付きパイプなど、ふつうのファイルとディレクトリのほかのものは、開かずに（開くと待つことがあるため）、無いものとする。

**`Content-Type`**

- ファイルの名前の拡張子（大文字と小文字は区別しない）で、次の表から決める（404のページも）。表に無いもの（拡張子の無いものも）は、`application/octet-stream` にする。システムの `mime.types` などは読まない（同じリリースを、どのマシンでも、同じ `Content-Type` で配信するため）。中身から推測もしない。

| 拡張子 | `Content-Type` |
| --- | --- |
| `.html`・`.htm` | `text/html; charset=utf-8` |
| `.css` | `text/css; charset=utf-8` |
| `.js`・`.mjs` | `text/javascript; charset=utf-8` |
| `.json`・`.map` | `application/json` |
| `.webmanifest` | `application/manifest+json` |
| `.xml` | `application/xml`（フィードとサイトマップ。6.6.8） |
| `.txt` | `text/plain; charset=utf-8` |
| `.csv` | `text/csv; charset=utf-8` |
| `.pdf` | `application/pdf` |
| `.jpg`・`.jpeg` | `image/jpeg` |
| `.png` | `image/png` |
| `.gif` | `image/gif` |
| `.webp` | `image/webp` |
| `.avif` | `image/avif` |
| `.svg` | `image/svg+xml` |
| `.ico` | `image/x-icon` |
| `.woff` | `font/woff` |
| `.woff2` | `font/woff2` |
| `.ttf` | `font/ttf` |
| `.otf` | `font/otf` |
| `.mp4` | `video/mp4` |
| `.webm` | `video/webm` |
| `.mp3` | `audio/mpeg` |
| `.wasm` | `application/wasm` |
| ほか | `application/octet-stream` |

**ヘッダー**

- サーバーの返すどの応答にも、次の2つを付ける（Goの `net/http` が、上記の「応答の順」より前に返すもの（壊れたリクエストへの400、`OPTIONS *` への200）には付かない）。

```text
X-Content-Type-Options: nosniff
Content-Security-Policy: script-src 'self'; style-src 'self'; object-src 'none'; base-uri 'self'
```

- `nosniff`：ブラウザーは、`Content-Type` のとおりに扱い、中身から推測しない。
- CSP：スクリプトとCSSは、サイトのもの（同じオリジンのファイル）だけを使える。ブラウザーは、インラインスクリプト（`<script>` の中身・イベントハンドラーの属性・`javascript:` のURL）と、インラインのスタイル（`style` の属性・`<style>` の要素）と、ほかのサイトのスクリプトとCSSを止める。`object-src 'none'` は `<object>`・`<embed>` を、`base-uri 'self'` は、ほかのサイトを指す `<base>` を止める。
- ビルドの出力は、インラインのスタイルを使わない（6.5.3の「出力」）ので、このCSPのまま動く。テーマや本体の変更が、インラインのスタイルを持ち込めば、ブラウザーが止めて、コンソールに示すので、6.5.3の規則を確かめることにもなる。
- 構造化データの `<script type="application/ld+json">`（6.8）は、実行しないデータなので、止まらない。
- テーマは、インラインスクリプトと、ほかのサイトのスクリプトとCSS（Webフォントのサービスのものなど）を使えない（スクリプトとCSSは、`assets/` に置く。5.4.7）。`html` ブロックのスクリプトを許すかは6.12の6。
- 画像・iframe・フォント・動画などは制限しない（`default-src` を書かない）。埋め込み（6.5.4）は、ほかのサイトのiframeで、`html`・`legacy` の画像と、`html` のiframeにも、ほかのサイトのものがある（6.12の98・99）ため。
- 書き出すNginxとApacheの設定（6.6.6）には、いまは、これらのヘッダーを書かない。CSPを変えられるようにするか（インラインスクリプトや、ほかのサイトのスクリプトの要るテーマのため）と、ほかのヘッダーは6.12の122。

**HTTPと時間の上限**

- 暗号化しないHTTP（HTTP/1.1）だけで、TLS（HTTPS。9.3）は、まだ無い。
- 時間の上限（Goの `http.Server` の項目）：

| 上限 | 時間 |
| --- | --- |
| リクエストのヘッダーを受け取るまで（`ReadHeaderTimeout`） | 10秒 |
| 本文も含めて、リクエストを受け取るまで（`ReadTimeout`） | 30秒 |
| 次のリクエストを待つ、使い回す接続（`IdleTimeout`） | 120秒 |
| 応答を送り終えるまで（`WriteTimeout`） | なし |

- ヘッダーと本文の上限は、少しずつ送るクライアントや、送ると言った本文を送らないクライアント（本文は使わないが、Goの `net/http` は、応答の前に読む）が、接続を持ち続けないため。応答の送信には上限を付けない。遅い回線での大きいファイルのダウンロード（30秒を超えるものも）を切らないため。受け取らないクライアントも接続を持ち続けられることは、6.12の124。

**エラーの記録**

- リリースの問題（上記の3）と、ファイルの問題（公開ディレクトリを開けない、外を指すシンボリックリンク、読めないファイルなど。404のページのファイルのものも）は、標準エラーに、日時・メソッド・リクエストのターゲット（`"` で囲む。制御文字や双方向の書式文字を含むことがあるため）・エラーを、1行に記録する（`2026/11/03 01:02:03 GET "/": no release is published in /srv/site`）。Goの `net/http` のエラーも、日時を付けて、同じく書く。書けなくても（読む側の終わったパイプでも）、サーバーは止まらない（9.4の「終了コード」）。
- 404のページのファイルが読めないとき（外を指すリンクなど）は、記録して、ただの404を返す。
- ほかの応答（200・206・301・302・304・404・405など）は記録しない。アクセスログは、まだ無い（6.12の122）。
