const labels = {
  options: ["Service settings", "サービス設定", "Ajustes del servicio", "Paramètres du service"],
  management: ["Account management URL", "会員管理 URL", "URL de gestión de cuenta", "URL de gestion du compte"],
  support: ["Support URL", "サポート URL", "URL de ayuda", "URL d’assistance"],
  events: ["Event delivery URL", "イベント配信 URL", "URL de eventos", "URL des événements"],
  logout: ["Back-channel logout URL", "バックチャネルログアウト URL", "URL de cierre de sesión de servidor", "URL de déconnexion serveur"],
  redirects: ["Post-logout URLs, one per line", "ログアウト後の URL（1行に1件）", "URL de retorno tras salir, una por línea", "URL après déconnexion, une par ligne"],
  resource: ["API audience client ID", "API の対象 Client ID", "ID de cliente de la API", "ID client de l’API"],
  refresh: ["Allow rotating refresh tokens", "Refresh Token のローテーションを許可", "Permitir renovación rotativa", "Autoriser les jetons de renouvellement rotatifs"],
  recovery: ["Allow recovery policy checks for this first-party service", "自社サービスによる復旧ポリシー確認を許可", "Permitir comprobar la protección de recuperación", "Autoriser la vérification de la protection de récupération"],
  native: ["Public native app", "公開 Native App", "Aplicación nativa pública", "Application native publique"],
  staff: ["Delegated access", "管理権限の委任", "Acceso delegado", "Accès délégué"],
  access: ["Changes end all sessions, remove external sign-in and recovery codes, and require independent recovery.", "変更すると全セッションが終了し、外部ログインと復旧コードが解除されます。復旧には運営者による本人確認が必要です。", "El cambio cierra las sesiones, quita el acceso externo y los códigos y exige verificación independiente.", "La modification ferme les sessions, supprime la connexion externe et les codes et exige une vérification indépendante."],
  help: ["Support (read only)", "サポート（閲覧のみ）", "Asistencia (solo lectura)", "Assistance (lecture seule)"],
  audit: ["Audit (read only)", "監査（閲覧のみ）", "Auditoría (solo lectura)", "Audit (lecture seule)"],
  clients: ["Client management", "Client 管理", "Gestión de clientes", "Gestion des clients"],
  none: ["No delegation", "委任なし", "Sin delegación", "Aucune délégation"],
  upload: ["Upload profile icon", "アイコンをアップロード", "Subir icono", "Importer une icône"],
  imageHelp: ["JPEG or PNG. The square icon is shared with apps approved for picture when the picture URL is empty.", "JPEG または PNG。画像 URL が空の場合、画像の共有を許可したアプリに正方形のアイコンが提供されます。", "JPEG o PNG. Se comparte con aplicaciones autorizadas si la URL está vacía.", "JPEG ou PNG. Icône partagée avec les applications autorisées si l’URL est vide."],
  remove: ["Remove uploaded icon", "アップロードしたアイコンを削除", "Eliminar icono", "Supprimer l’icône"],
  failed: ["The icon could not be saved.", "アイコンを保存できませんでした。", "No se pudo guardar el icono.", "Impossible d’enregistrer l’icône."],
} as const;
export function platformText(language: string) {
  const i = ["en", "ja", "es", "fr"].indexOf(language);
  return (key: keyof typeof labels) => labels[key][Math.max(0, i)];
}
