import type { Language } from "../infrastructure/browser/language";

// Edition 3. Review all translations against the same Japanese clauses.
// These are plain text, including the current issuer name when copied for editing.
const standard = {
  ja: (service: string) => `1. 本規約とサービスの内容
本規約は、${service}（以下「本サービス」）の利用条件を定めます。本サービスの運営者は、アカウントの登録・管理と、連携アプリへのログインに必要な認証機能を提供します。各アプリの利用には、そのアプリの規約も適用されます。

2. 登録とアカウントの保護
ご自身が管理するメールアドレスを確認し、パスキーを登録してください。管理者の初回登録は運営者が本人確認のうえ案内します。端末とメールアカウントを安全に管理し、確認リンクを他人に渡さないでください。パスキーは追加・削除できます。すべてのパスキーを失った場合、メールでの復旧を有効にしている方は登録メールアドレスで復旧を申請できます。管理者とメールでの復旧を無効にした方には、運営者による別の本人確認が必要です。

3. 利用しやすさと安全性のために使う情報
運営者は、アカウントの作成、本人確認、ログインおよび復旧に、メールアドレスやパスキーの公開鍵などを使用します。端末の暗証番号や生体情報は受け取りません。登録メールアドレスは、メールアドレスの変更など安全に関わる操作の通知と、第7項の重要なお知らせにも使用します。
初回の入力の手間を減らすため、登録時にブラウザから取得できる言語とタイムゾーンをプロフィールの初期値にします。プロフィールの各項目は後から変更・削除できます。画面やメールに使う言語は別に選択します。
不正利用の防止と問題の調査のため、短時間の繰り返し操作を制限し、アカウントの変更や管理操作の記録を確認します。

4. 連携アプリへの情報提供
連携を許可したすべてのアプリに、本サービスのアカウントごとに共通の ID を渡します。運営者が異なるアプリ同士でも、この ID を照合して同じアカウントだと判断できます。許可された範囲で、メールアドレスと確認状態、ニックネーム、画像の URL、言語、タイムゾーンを提供する場合があります。これらの情報の提供には、自社運営を含む各アプリについて個別に同意を求めます。アカウント画面で同意の撤回や連携の解除ができます。各アプリからの退会には別の手続きが必要です。すでに提供した情報の取り扱いは各アプリにご確認ください。

5. 禁止行為と利用制限
なりすまし、不正アクセス、他人の権利を侵害する行為、サービスを妨害する行為を禁止します。運営者は、規約違反や不正利用のおそれがある場合、調査やアカウントの利用制限を行うことがあります。

6. サービスの変更・停止と退会
運営者は保守、障害対応や安全確保のため、本サービスを変更・停止することがあります。退会するには管理者にアカウント削除を依頼してください。削除は取り消せず、同じメールアドレスで再登録しても別のアカウントになります。識別子の再利用を防ぐ記録や必要な監査記録は削除後も残ります。

7. 重要なお知らせ
運営者は、本サービスの提供・運営に関する重要なお知らせを、利用者が登録したメールアドレス宛てに送信することがあります。これには、本規約の重要な変更、サービスの停止を伴うメンテナンス、障害の発生・復旧、セキュリティ上必要な対応のご案内などが含まれます。これらの通知に広告・宣伝は含めません。

8. 規約の変更とお問い合わせ
運営者は必要に応じて本規約を変更し、変更内容と適用開始日を本サービス上の案内や登録メールアドレスへの連絡などでお知らせします。規約やアカウントに関するお問い合わせは、本サービスの運営者が案内する窓口にお寄せください。`,

  en: (service: string) => `1. Scope and service
These terms cover your use of ${service}. The service operator lets you register and manage an account and verifies your identity when you sign in to connected apps. Each app also has its own terms.

2. Registration and account protection
Verify an email address you control and register a passkey. The operator verifies the first administrator’s identity separately and provides setup instructions. Protect your devices and mailbox and keep verification links private. You can add and remove passkeys. If you lose all of them and email recovery is enabled, you can request recovery through your registered address. Administrators and people who disable email recovery require independent verification by the operator.

3. Information used for convenience and security
The operator uses your email address and passkey information, including public keys, to create your account, verify your identity, sign you in and help you recover access. The service never receives your device PIN or biometric data. Your registered address also receives security notifications such as email changes and the important notices described in section 7.
To save you time, the service uses the language and time zone available from your browser at registration as initial profile values. You can change or clear your profile fields later. The language of the interface and emails is selected separately.
To prevent misuse and investigate problems, the operator limits repeated requests over short periods and reviews records of account changes and administrative actions.

4. Sharing with connected apps
Every app you connect to this service receives the same account ID. Even apps run by different organizations can match this ID to recognize the same account. Within their permissions, apps may also receive your email address and its verification status, nickname, picture URL, language and time zone. Each app, including those run by the operator, needs separate consent to receive these details. You can withdraw consent or disconnect an app in your account. Leaving the app is a separate step. Contact the app about information it already received.

5. Prohibited conduct and restrictions
Do not impersonate others, access accounts without permission, violate others’ rights or interfere with the service. The operator may investigate and restrict access if it suspects misuse or a breach of these terms.

6. Changes, interruptions and account closure
The operator may change or suspend the service for maintenance, incident response or security. To close your account, ask an administrator to delete it. Deletion is permanent. Registering again with the same email address creates a different account. Records that prevent identifier reuse and necessary audit records remain after deletion.

7. Important notices
The service operator may send important notices about the provision and operation of the service to your registered email address. These notices may include significant changes to these terms, scheduled maintenance that interrupts service, outages and restoration of service, or steps you need to take to protect your account. These notices do not include advertising or promotional content.

8. Changes to these terms and contact
The operator may revise these terms as needed and will announce the changes and their effective date through channels such as the service or your registered email address. For questions about the terms or your account, use the contact channel provided by the service operator.`,

  es: (service: string) => `1. Ámbito y servicio
Estas condiciones regulan el uso de ${service}. El responsable del servicio le permite registrar y gestionar su cuenta y verifica su identidad al iniciar sesión en aplicaciones conectadas. Cada aplicación también tiene sus propias condiciones.

2. Registro y protección de la cuenta
Verifique una dirección de correo que controle y registre una llave de acceso. El responsable verifica por separado la identidad del primer administrador y le facilita instrucciones. Proteja sus dispositivos y su correo y no comparta enlaces de verificación. Puede añadir y eliminar llaves de acceso. Si las pierde todas y la recuperación por correo está activa, puede solicitarla mediante el correo registrado. El responsable deberá verificar por separado la identidad de los administradores y de quienes desactiven la recuperación por correo.

3. Información para facilitar el uso y mejorar la seguridad
El responsable usa su correo y los datos de las llaves de acceso, incluidas las claves públicas, para crear la cuenta, verificar su identidad, iniciar sesión y recuperar el acceso. El servicio nunca recibe el PIN del dispositivo ni datos biométricos. También usa el correo registrado para avisar de operaciones de seguridad, como un cambio de correo, y enviar los avisos del apartado 7.
Para ahorrarle tiempo, al registrarse se usan el idioma y la zona horaria disponibles en el navegador como valores iniciales del perfil. Puede modificar o eliminar los datos del perfil después. El idioma de la interfaz y de los correos se elige por separado.
Para evitar abusos e investigar problemas, el responsable limita las solicitudes repetidas en intervalos cortos y revisa los registros de cambios de cuenta y operaciones administrativas.

4. Datos compartidos con aplicaciones conectadas
Todas las aplicaciones que conecta a este servicio reciben el mismo identificador de cuenta. Incluso las aplicaciones de distintas organizaciones pueden compararlo para reconocer la misma cuenta. Según sus permisos, también pueden recibir su correo y su estado de verificación, apodo, URL de imagen, idioma y zona horaria. Cada aplicación, incluidas las del responsable del servicio, necesita su consentimiento por separado para recibir estos datos. Puede retirar su consentimiento o desvincular una aplicación desde su cuenta. La baja en la aplicación se tramita por separado. Consulte a cada aplicación sobre los datos que ya recibió.

5. Conductas prohibidas y restricciones
Se prohíbe suplantar identidades, acceder sin autorización, vulnerar derechos de otras personas o interferir con el servicio. El responsable puede investigar y restringir el acceso si sospecha un abuso o incumplimiento de estas condiciones.

6. Cambios, interrupciones y cierre de la cuenta
El responsable puede modificar o suspender el servicio por mantenimiento, incidencias o seguridad. Para cerrar la cuenta, solicite su eliminación al administrador. La eliminación es irreversible. Volver a registrarse con el mismo correo crea otra cuenta. Se conservan los registros que impiden reutilizar identificadores y los registros de auditoría necesarios.

7. Avisos importantes
El responsable del servicio podrá enviar a la dirección de correo electrónico que haya registrado avisos importantes sobre la prestación y el funcionamiento del servicio. Estos avisos pueden incluir cambios importantes en estas condiciones, tareas de mantenimiento que interrumpan el servicio, incidencias y el restablecimiento del servicio, así como medidas que deba tomar para proteger su cuenta. Estos avisos no incluirán publicidad ni contenido promocional.

8. Cambios en las condiciones y contacto
El responsable puede revisar estas condiciones cuando sea necesario. Comunicará los cambios y la fecha de entrada en vigor a través del servicio, del correo registrado u otros canales. Para consultas sobre las condiciones o su cuenta, utilice el canal de contacto indicado por el responsable del servicio.`,

  fr: (service: string) => `1. Champ d’application et service
Ces conditions régissent votre utilisation de ${service}. L’exploitant du service vous permet de créer et de gérer votre compte et vérifie votre identité lors de la connexion aux applications liées. Chaque application a également ses propres conditions.

2. Inscription et protection du compte
Vérifiez une adresse électronique que vous contrôlez et enregistrez une clé d’accès. L’exploitant vérifie séparément l’identité du premier administrateur et lui fournit les instructions nécessaires. Protégez vos appareils et votre messagerie et gardez les liens de vérification confidentiels. Vous pouvez ajouter et supprimer des clés d’accès. Si vous les perdez toutes et que la récupération par e-mail est activée, vous pouvez la demander via votre adresse enregistrée. Pour les administrateurs et les personnes qui désactivent la récupération par e-mail, l’exploitant doit vérifier leur identité séparément.

3. Informations utilisées pour simplifier et sécuriser l’accès
L’exploitant utilise votre adresse et les données des clés d’accès, dont les clés publiques, pour créer votre compte, vérifier votre identité, vous connecter et vous aider à récupérer votre compte. Le service ne reçoit jamais le code confidentiel de votre appareil ni vos données biométriques. Votre adresse enregistrée sert aussi à vous avertir des opérations liées à la sécurité, comme un changement d’adresse, et à envoyer les informations de l’article 7.
Pour vous faire gagner du temps, le service initialise votre profil avec la langue et le fuseau horaire fournis par votre navigateur lors de l’inscription, si disponibles. Vous pouvez modifier ou effacer les champs du profil. La langue de l’interface et des courriels se choisit séparément.
Pour prévenir les abus et analyser les incidents, l’exploitant limite les demandes répétées sur de courtes périodes et consulte les journaux des modifications de comptes et des opérations administratives.

4. Informations transmises aux applications liées
Toutes les applications que vous associez à ce service reçoivent le même identifiant de compte. Même les applications de différents organismes peuvent le comparer pour reconnaître le même compte. Selon leurs autorisations, elles peuvent aussi recevoir votre adresse et son état de vérification, votre pseudonyme, l’URL de votre image, votre langue et votre fuseau horaire. Votre consentement est demandé séparément pour chaque application qui reçoit ces données, y compris celles de l’exploitant. Vous pouvez retirer votre consentement ou dissocier une application depuis votre compte. La désinscription de l’application se fait séparément. Contactez chaque application au sujet des données déjà reçues.

5. Interdictions et restrictions
Il est interdit d’usurper une identité, d’accéder au service sans autorisation, de porter atteinte aux droits d’autrui ou de perturber le service. En cas de soupçon d’abus ou de manquement à ces conditions, l’exploitant peut enquêter et restreindre l’accès.

6. Modifications, interruptions et fermeture du compte
L’exploitant peut modifier ou suspendre le service pour maintenance, gestion d’incident ou sécurité. Pour fermer votre compte, demandez sa suppression à un administrateur. La suppression est définitive. Une nouvelle inscription avec la même adresse crée un autre compte. Les données empêchant la réutilisation des identifiants et les journaux d’audit nécessaires sont conservés.

7. Informations importantes
L’exploitant du service peut envoyer des informations importantes sur la fourniture et le fonctionnement du service à l’adresse électronique que vous avez enregistrée. Ces informations peuvent concerner des modifications importantes des présentes conditions, des opérations de maintenance entraînant une interruption du service, des pannes et le rétablissement du service, ou encore les mesures à prendre pour protéger votre compte. Ces messages ne contiennent ni publicité ni contenu promotionnel.

8. Modifications des conditions et contact
L’exploitant peut réviser ces conditions si nécessaire. Il annoncera les modifications et leur date d’entrée en vigueur via le service, votre adresse enregistrée ou d’autres canaux. Pour toute question sur les conditions ou votre compte, utilisez le moyen de contact indiqué par l’exploitant du service.`,
} satisfies Record<Language, (service: string) => string>;

export function standardTerms(language: Language, service: string) {
  return standard[language](service);
}
