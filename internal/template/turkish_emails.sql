-- Kept out of queries.sql, whose loader joins lines, so the emails stay readable in the editor.
UPDATE templates t SET subject = v.subject, body = v.body
FROM (VALUES
('Conversation assigned', 'Size yeni bir görüşme atandı', '
<p>Merhaba {{ .Recipient.FirstName }},</p>

<p>Size yeni bir görüşme atandı:</p>

<div>
  Referans numarası: {{ .Conversation.ReferenceNumber }}<br>
  Konu: {{ .Conversation.Subject }}
</div>

<p>
  <a href="{{ RootURL }}/inboxes/assigned/conversation/{{ .Conversation.UUID }}">Görüşmeyi aç</a>
</p>

<p>
  İyi çalışmalar,<br>
  TurizmPlus Desk
</p>
'),
('New reply from contact', '#{{ .Conversation.ReferenceNumber }} numaralı görüşmede yeni yanıt', '
<p>Merhaba {{ .Recipient.FirstName }},</p>

<p>{{ .Author.FullName }} size atanmış bir görüşmeye yanıt verdi:</p>

<div>
  Referans numarası: {{ .Conversation.ReferenceNumber }}<br>
  Konu: {{ .Conversation.Subject }}
</div>

<blockquote style="background-color: #f5f5f5; padding: 12px; margin: 16px 0; border-left: 4px solid #ddd;">
{{ .Message.Content }}
</blockquote>

<p>
  <a href="{{ RootURL }}/inboxes/assigned/conversation/{{ .Conversation.UUID }}">Görüşmeyi aç</a>
</p>

<p>
  İyi çalışmalar,<br>
  TurizmPlus Desk
</p>
'),
('New reply on participating conversation', '#{{ .Conversation.ReferenceNumber }} numaralı görüşmede yeni yanıt', '
<p>Merhaba {{ .Recipient.FirstName }},</p>

<p>{{ .Author.FullName }} sizin de katıldığınız bir görüşmeye yanıt verdi:</p>

<div>
  Referans numarası: {{ .Conversation.ReferenceNumber }}<br>
  Konu: {{ .Conversation.Subject }}
</div>

<blockquote style="background-color: #f5f5f5; padding: 12px; margin: 16px 0; border-left: 4px solid #ddd;">
{{ .Message.Content }}
</blockquote>

<p>
  <a href="{{ RootURL }}/inboxes/assigned/conversation/{{ .Conversation.UUID }}">Görüşmeyi aç</a>
</p>

<p>
  İyi çalışmalar,<br>
  TurizmPlus Desk
</p>
'),
('Conversation reopened', '#{{ .Conversation.ReferenceNumber }} numaralı görüşme yeniden açıldı', '
<p>Merhaba {{ .Recipient.FirstName }},</p>

<p>{{ .Author.FullName }} yanıt verdi ve size atanmış görüşme yeniden açıldı:</p>

<div>
  Referans numarası: {{ .Conversation.ReferenceNumber }}<br>
  Konu: {{ .Conversation.Subject }}
</div>

<blockquote style="background-color: #f5f5f5; padding: 12px; margin: 16px 0; border-left: 4px solid #ddd;">
{{ .Message.Content }}
</blockquote>

<p>
  <a href="{{ RootURL }}/inboxes/assigned/conversation/{{ .Conversation.UUID }}">Görüşmeyi aç</a>
</p>

<p>
  İyi çalışmalar,<br>
  TurizmPlus Desk
</p>
'),
('SLA breach warning', 'SLA uyarısı: #{{ .Conversation.ReferenceNumber }} numaralı görüşmenin süresi dolmak üzere ({{ .SLA.Metric }})', '
<p>Merhaba {{ .Recipient.FirstName }},</p>

<p>#{{ .Conversation.ReferenceNumber }} numaralı görüşmenin SLA süresi dolmak üzere.</p>

<p>
  Ayrıntılar:<br>
  - Referans numarası: {{ .Conversation.ReferenceNumber }}<br>
  - Ölçüt: {{ .SLA.Metric }}<br>
  - Kalan süre: {{ .SLA.DueIn }}
</p>

<p>
  <a href="{{ RootURL }}/inboxes/assigned/conversation/{{ .Conversation.UUID }}">Görüşmeyi aç</a>
</p>

<p>
  İyi çalışmalar,<br>
  TurizmPlus Desk
</p>
'),
('SLA breached', 'Acil: #{{ .Conversation.ReferenceNumber }} numaralı görüşmenin SLA süresi aşıldı ({{ .SLA.Metric }})', '
<p>Merhaba {{ .Recipient.FirstName }},</p>

<p>#{{ .Conversation.ReferenceNumber }} numaralı görüşmenin SLA süresi aşıldı. Lütfen hemen ilgilenin.</p>

<p>
  Ayrıntılar:<br>
  - Referans numarası: {{ .Conversation.ReferenceNumber }}<br>
  - Ölçüt: {{ .SLA.Metric }}<br>
  - Gecikme: {{ .SLA.OverdueBy }}
</p>

<p>
  <a href="{{ RootURL }}/inboxes/assigned/conversation/{{ .Conversation.UUID }}">Görüşmeyi aç</a>
</p>

<p>
  İyi çalışmalar,<br>
  TurizmPlus Desk
</p>
'),
('Mentioned in conversation', '{{ .MentionedBy.FullName }} #{{ .Conversation.ReferenceNumber }} numaralı görüşmede sizden bahsetti', '
<p>Merhaba {{ .Recipient.FirstName }},</p>

<p>{{ .MentionedBy.FullName }} #{{ .Conversation.ReferenceNumber }} numaralı görüşmedeki bir iç notta sizden bahsetti.</p>

<blockquote style="background-color: #f5f5f5; padding: 12px; margin: 16px 0; border-left: 4px solid #ddd;">
{{ .Message.Content }}
</blockquote>

<p>
  <a href="{{ RootURL }}/inboxes/mentioned/conversation/{{ .Conversation.UUID }}?scrollTo={{ .Message.UUID }}">Görüşmeyi aç</a>
</p>

<p>
  İyi çalışmalar,<br>
  TurizmPlus Desk
</p>
'),
('CSAT request', '', '
<p style="margin: 0 0 4px; font-size: 15px; color: #374151; text-align: center; line-height: 1.5;">
  <strong style="color: #111827;">#{{ .Conversation.ReferenceNumber }}</strong> numaralı görüşmeniz çözüldü.
</p>
<p style="margin: 0 0 28px; font-size: 13px; color: #9ca3af; text-align: center;">
  Nasıl geçtiğini sizden duymak isteriz.
</p>
<p style="margin: 0 0 20px; font-size: 14px; font-weight: 600; color: #374151; text-align: center;">
  Deneyiminizi nasıl değerlendirirsiniz?
</p>
<div style="text-align: center; margin: 0 auto; max-width: 400px; font-size: 0;">
  <div style="display: inline-block; width: 72px; text-align: center; vertical-align: top; padding: 4px 0;">
    <a href="{{ .CSATLink }}?rating=1" style="text-decoration: none; display: block;">
      <span style="font-size: 34px; display: block; line-height: 1.4;">&#128546;</span>
      <span style="font-size: 10px; display: block; font-weight: 600; color: #b0b5bd; letter-spacing: 0.05em; margin-top: 4px;">KÖTÜ</span>
    </a>
  </div>
  <div style="display: inline-block; width: 72px; text-align: center; vertical-align: top; padding: 4px 0;">
    <a href="{{ .CSATLink }}?rating=2" style="text-decoration: none; display: block;">
      <span style="font-size: 34px; display: block; line-height: 1.4;">&#128533;</span>
      <span style="font-size: 10px; display: block; font-weight: 600; color: #b0b5bd; letter-spacing: 0.05em; margin-top: 4px;">ORTA</span>
    </a>
  </div>
  <div style="display: inline-block; width: 72px; text-align: center; vertical-align: top; padding: 4px 0;">
    <a href="{{ .CSATLink }}?rating=3" style="text-decoration: none; display: block;">
      <span style="font-size: 34px; display: block; line-height: 1.4;">&#128522;</span>
      <span style="font-size: 10px; display: block; font-weight: 600; color: #b0b5bd; letter-spacing: 0.05em; margin-top: 4px;">İYİ</span>
    </a>
  </div>
  <div style="display: inline-block; width: 72px; text-align: center; vertical-align: top; padding: 4px 0;">
    <a href="{{ .CSATLink }}?rating=4" style="text-decoration: none; display: block;">
      <span style="font-size: 34px; display: block; line-height: 1.4;">&#128515;</span>
      <span style="font-size: 10px; display: block; font-weight: 600; color: #b0b5bd; letter-spacing: 0.05em; margin-top: 4px;">ÇOK İYİ</span>
    </a>
  </div>
  <div style="display: inline-block; width: 72px; text-align: center; vertical-align: top; padding: 4px 0;">
    <a href="{{ .CSATLink }}?rating=5" style="text-decoration: none; display: block;">
      <span style="font-size: 34px; display: block; line-height: 1.4;">&#129321;</span>
      <span style="font-size: 10px; display: block; font-weight: 600; color: #b0b5bd; letter-spacing: 0.05em; margin-top: 4px;">MÜKEMMEL</span>
    </a>
  </div>
</div>
')
) AS v(name, subject, body)
WHERE t.name = v.name AND t.is_builtin AND t.updated_at = t.created_at;
