// Built-in status and priority names, stored in the database in English. The API expects them unchanged.
const DEFAULT_NAMES = ['Open', 'Snoozed', 'Resolved', 'Closed', 'Low', 'Medium', 'High']

export const translateDefaultName = (t, name) =>
  DEFAULT_NAMES.includes(name) ? t(`globals.terms.${name.toLowerCase()}`) : name
