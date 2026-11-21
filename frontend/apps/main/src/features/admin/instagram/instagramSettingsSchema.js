import * as z from 'zod'

export const createFormSchema = (t) =>
  z.object({
    app_id: z.string().trim().regex(/^\d*$/, t('admin.instagram.appID.invalid')),
    app_secret: z.string().optional(),
    webhook_verify_token: z
      .string()
      .refine(
        (v) => v === '' || v.includes('•') || v.length >= 16,
        t('admin.instagram.verifyToken.tooShort')
      )
  })
