# ATS research and Jobifai gap analysis

Research checked 17 December 2026. This document separates vendor evidence from implementation conclusions. ATS configuration varies by employer, job and connected screening products. A parseable resume does not guarantee an interview or a high rank.

## Which systems to prioritize

[Apps Run the World's December 2026 market report](https://www.appsruntheworld.com/top-10-hcm-software-vendors-in-applicant-tracking-market-segment/) ranks 2025 ATS **software revenue** as iCIMS, Oracle, Workday, SAP, Greenhouse, UKG, Employ (Lever, JazzHR, Jobvite), Dayforce, Paycom and Bullhorn. It estimates iCIMS at 11.4% of revenue and the top ten at 56.9%. Revenue share is not the share of employers, job postings or applications. The report's detailed shares are paywalled, and its ranking should not be treated as a universal count of ATS installations.

For Jobifai, the first compatibility targets are the largest enterprise families (iCIMS, Oracle, Workday, SAP), Greenhouse, and the Employ systems. We should also test employer hosted forms and job board direct apply flows separately: a job board is often an entry point that passes application data to an employer ATS, not the ATS itself. The specific ATS for a posting must be inferred from its actual destination, not the board carrying the listing.

## What an application passes through

1. **Capture:** The candidate submits a form, often through a career site, a job board integration or a redirect. The resume is stored as an attachment, and answers become structured fields.
2. **Parsing:** Some systems extract name, contact details, experience, education and skills from the file. Greenhouse describes this as auto filling candidate profile fields from the resume; a failed parse can leave the file attached without populated fields ([Greenhouse parsing failures](https://support.greenhouse.io/hc/en-us/articles/200989175-Unsuccessful-resume-parse)). Lever likewise describes extracting resume details into a candidate profile ([Lever resume parsing](https://help.lever.co/s/article/Understanding-Resume-Parsing)).
3. **Employer rules:** Employers may filter or reject using answers to custom questions. Greenhouse's Auto-Reject rule is explicitly based on question responses ([application rules](https://support.greenhouse.io/hc/en-us/articles/203105595-Application-rules-overview)), so resume keyword changes cannot fix a disqualifying answer.
4. **Search and matching:** Depending on purchased features and configuration, recruiters can search profiles and use matching or ranking. [Workday describes AI matching](https://www.workday.com/en-au/topics/ai/ai-in-recruiting.html) on skills, experience and other role factors. This does not disclose a universal Workday scoring formula.
5. **Human process:** Recruiters and hiring teams review records, conduct interviews and decide progression. The exact decision criteria are organization specific. No credible source supports a universal ATS keyword density threshold or a guarantee of reaching the top of a shortlist.

## Resume file and format evidence

Greenhouse accepts `.doc`, `.docx`, `.pdf`, `.rtf` and `.txt` for candidate uploads ([supported formats](https://support.greenhouse.io/hc/en-us/articles/360052218132-Supported-formats-for-resumes-cover-letters-and-other-candidate-uploads)). Its parser has a stricter **2.5 MB parsing limit** even though uploads may be larger. It lists image based resumes, graphics, photos, word art, tables, headers/footers, text boxes, column layouts, unclear section structure and letter spacing as causes of partial or failed parsing ([parsing failures](https://support.greenhouse.io/hc/en-us/articles/200989175-Unsuccessful-resume-parse)). These are documented Greenhouse behaviors and practical cross platform design signals, not proof that every ATS has identical limits.

The safe default for generated resumes is selectable text in a conventional PDF or DOCX, one reading column, explicit section headings, contact details in the document body, full job titles and recognizable dates. An application should verify the destination's accepted file types and size limit. A text extraction round trip can catch an image only PDF or broken reading order; it cannot prove the employer's parser or ranking result.

## Jobifai comparison

| Area | Current code | Assessment |
| --- | --- | --- |
| Job fit | `internal/resume/scorer.go` scores skills, years, seniority, industry and location from the profile and job text; `internal/bot/manager.go` uses a configurable threshold. | Useful for choosing applications. It is Jobifai's score, not an employer ATS score. Job descriptions may omit actual knockout rules. |
| Resume tailoring | `internal/resume/tailor.go` prompts for factual tailoring and relevant experience. It now rejects changes or omissions to job titles, employers, job locations and dates, and to degree, institution, education location, field and dates. | The structural history fields are protected. Rewritten prose and claims still need candidate review. |
| File rendering | `internal/resume/renderer.go` generates text based PDFs. Earlier output placed company, location and dates together on a dot separated line; education did the same for institution and dates. | Current `jobifai-pdf-v3` uses one column and separate labelled lines for these fields. Older v1/v2 artifacts can still be downloaded while retained, but their renderer versions are no longer supported for reconstruction. Chrome tests cover default PDF text extraction and page boundaries for two jobs and one degree. Market styles and external parsers still need wider testing. |
| Original resume import | `internal/resume/file.go` extracts PDF and DOCX text and rejects image only PDFs. | Good input check. It does not validate the output PDF as a downstream ATS would parse it. |
| Application questions | `internal/applicationanswers/` tracks confirmed facts and uncertain answers; `internal/bot/adaptive_documents.go` holds ambiguous document fields. | Helps prevent incorrect knockout answers and wrong attachments. Destination specific screening rules cannot be known in advance. |
| Document choice | `docs/document-policies.md` describes site hosted, default and tailored modes plus review holds. | Users can still choose a site hosted or previously uploaded file that the new renderer cannot make parseable. |

## Changes made in this pass

- New resume PDFs use a single column for skills and contact information and preserve source document order across market styles.
- The default heading is now **Skills**, applicable to any profession.
- Jobs now render employer, location and dates on separate lines; education renders institution, location, start and completion separately. A country without a city is included in the contact location.
- The profile schema and editor include an optional institution location. Resume extraction requests it only when the source states it.
- Tailoring rejects model output that drops or changes the key work and education fields, including locations.
- Rendering is versioned as `jobifai-pdf-v3`; this is the only supported renderer. Previously saved v1/v2 PDFs remain available only while their original artifacts are retained and cannot be reconstructed if those artifacts are missing.

## Validation needed before claiming broad ATS compatibility

1. Create a small, profession diverse fixture set with long names, international characters, multiple roles, education, licenses, projects and links. Render each supported market style. Extract text from every PDF and assert contact details, section headings and role/company/date sequence appear in the expected order. Check files below the destination's stated parse limit.
2. Test real applications in authorized sandbox accounts or vendor test environments for Greenhouse, Workday, iCIMS, Oracle and SAP. Compare the submitted resume and form answers to the resulting parsed candidate profile. Record omissions and errors by vendor and style. Avoid live applications as a compatibility test.
3. Measure application outcomes separately: submission confirmed, parsed fields correct, passed question rules, recruiter review and interview. No single parse or match score is a valid proxy for final ranking.
4. Add a candidate visible preflight report showing resume text extraction, missing contact or dates, file size, required job criteria evidenced by the profile, and unanswered eligibility questions. Require review when a hard requirement is unknown rather than manufacturing a matching answer.

The target is a truthful, complete and readable application that reaches the employer's review workflow. Selection and ranking remain under employer control.
