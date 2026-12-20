import { useLanguage } from "./localization";

const messages = {
  help: ["Contact support", "サポートに問い合わせる", "Contactar con soporte", "Contacter l’assistance"],
  manage: ["Manage membership and data", "会員情報・データを管理", "Gestionar afiliación y datos", "Gérer l’adhésion et les données"],
  selected: ["Withdraw selected permissions", "選択した共有許可を取り消す", "Retirar permisos seleccionados", "Retirer les autorisations sélectionnées"],
  withdraw: ["Select details to stop sharing", "共有を停止する項目を選択", "Seleccione los datos que dejará de compartir", "Choisissez les données à ne plus partager"],
  choose: ["Choose what to share this time. Manage earlier permissions in Connected apps.", "今回共有する項目を選択してください。以前の共有許可は接続済みアプリで管理できます。", "Elija qué compartir esta vez. Gestione los permisos previos en las aplicaciones conectadas.", "Choisissez les données à partager cette fois. Gérez les autorisations précédentes dans les applications connectées."],
  offline: ["Allow this app to keep access when you’re away.", "アプリを使用していない間もアクセスを許可します。", "Permite que la aplicación conserve el acceso en su ausencia.", "Autorise l’application à conserver l’accès en votre absence."],
  resource: ["Allow access to this API", "次の API へのアクセスを許可します", "Permitir el acceso a esta API", "Autoriser l’accès à cette API"],
  terms: ["To sign in to apps, accept the current terms for this ID.", "アプリにログインするには、共通 ID の最新の利用規約に同意してください。", "Para acceder a las aplicaciones, acepte las condiciones vigentes de esta cuenta.", "Pour accéder aux applications, acceptez les conditions actuelles de ce compte."],
  publishTerms: ["Publishing a custom edition requires everyone to accept it before their next app sign-in.", "編集版を公開すると、全員が次回のアプリへのログイン前に同意する必要があります。", "Al publicar una edición personalizada, todos deberán aceptarla antes de volver a acceder a una aplicación.", "Après publication d’une nouvelle version personnalisée, chacun devra l’accepter avant sa prochaine connexion à une application."],
  accept: ["I accept these terms", "この規約に同意する", "Acepto estas condiciones", "J’accepte ces conditions"],
  previous: ["Earlier edition", "以前の版", "Edición anterior", "Version précédente"],
  latest: ["Last accepted edition", "最後に同意した版", "Última edición aceptada", "Dernière version acceptée"],
  accepted: ["Terms accepted", "規約への同意日時", "Condiciones aceptadas", "Conditions acceptées"],
  announcement: ["Important notice", "重要なお知らせ", "Aviso importante", "Avis important"],
  publishing: ["Publish a notice on the account page. Leave every translation empty to remove it.", "アカウント画面に表示します。すべての言語を空にして保存すると削除します。", "Publica un aviso en la cuenta. Deje todas las traducciones vacías para retirarlo.", "Publiez un avis sur la page du compte. Videz toutes les traductions pour le supprimer."],
  update: ["Verify and publish", "本人確認して公開", "Verificar y publicar", "Vérifier et publier"],
  request: ["Request deletion", "削除を申請する", "Solicitar la eliminación", "Demander la suppression"],
  confirm: ["I’m ready for an administrator to review deletion of this shared ID. This request does not delete my data immediately.", "共通 ID の削除手続きを管理者に依頼します。申請だけではデータは削除されません。", "Solicito que un administrador revise la eliminación de esta cuenta compartida. Mis datos no se eliminarán de inmediato.", "Je demande l’examen de la suppression du compte partagé. Cette demande ne supprime pas immédiatement mes données."],
  cases: ["Deletion requests", "削除申請", "Solicitudes de eliminación", "Demandes de suppression"],
  reviews: ["Review export and ownership transfers in each service. Keep offline services open for follow-up.", "各サービスのデータ出力と所有権移転を確認します。停止中のサービスは要対応のままにします。", "Revise la exportación y el traspaso en cada servicio. Deje pendientes los servicios sin conexión.", "Vérifiez les exports et les transferts dans chaque service. Gardez en attente les services hors ligne."],
  close: ["I have notified the requester. Close this case.", "申請者に連絡済みです。対応を完了します。", "Ya informé al solicitante. Cerrar el caso.", "J’ai prévenu le demandeur. Clore le dossier."],
  confirmed: ["Confirmed", "確認済み", "Confirmado", "Confirmé"],
  "follow-up": ["Follow-up required", "要対応", "Requiere seguimiento", "Suivi nécessaire"],
  pending: ["Pending", "未対応", "Pendiente", "En attente"],
  empty: ["No requests on this page.", "このページに申請はありません。", "No hay solicitudes en esta página.", "Aucune demande sur cette page."],
  add: ["Add another service", "サービスを追加する", "Añadir otro servicio", "Ajouter un service"],
  verify: ["Verify and update", "本人確認して更新", "Verificar y actualizar", "Vérifier et mettre à jour"],
  next: ["Next page", "次のページ", "Página siguiente", "Page suivante"],
  reload: ["Reload", "再読み込み", "Volver a cargar", "Recharger"],
  export: ["Download account data", "アカウント情報をダウンロード", "Descargar datos de la cuenta", "Télécharger les données du compte"],
  contents: ["The JSON file contains personal details, sharing settings and terms decisions. Keep it private. Get posts and other app data from each service.", "JSON ファイルには個人情報、共有設定、規約への同意履歴が含まれます。大切に保管してください。投稿などは各サービスから取得します。", "El archivo JSON contiene datos personales, permisos y aceptación de condiciones. Guárdelo de forma privada. Obtenga las publicaciones en cada servicio.", "Le fichier JSON comprend vos données, vos autorisations et vos acceptations des conditions. Conservez-le en lieu sûr. Demandez les publications à chaque service."],
  everywhere: ["Sign out on all devices and connected apps", "すべての端末と接続済みアプリからログアウト", "Salir de todos los dispositivos y aplicaciones conectadas", "Déconnecter tous les appareils et applications associés"],
} as const;

export function useCenterText() {
  const { language } = useLanguage();
  const index = { en: 0, ja: 1, es: 2, fr: 3 }[language];
  return (key: keyof typeof messages) => messages[key][index];
}
