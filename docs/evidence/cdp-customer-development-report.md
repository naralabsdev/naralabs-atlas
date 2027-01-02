Written for: the Ambassador Chapter Lead and reviewers of the NaraLabs follow-on funding (Customer Development Plan).

# Customer Development Report

**Project:** NaraLabs
**Period covered:** 30 December 2026 to 1 January 2027
**Evidence used:** developer survey (12 responses), usability test (4 testers), one developer interview, product demo recording, website traffic (Google Analytics, 30 December 2026 to 1 January 2027)

## 1. Key Findings

- Developers in this sample rate turning raw Soroban events into usable data as easy. This does not support the assumption that developers struggle with decoding, at least for the people reached so far.
- A shared registry of decoded event schemas is the most clearly wanted capability. 10 of 12 survey respondents rated it very useful, and the one interviewee said decoding support would save time.
- The Explorer could be used without help in the test. All 4 usability testers completed the three tasks (find a mainnet contract, find its schema, read a decoded event).
- Interest in event history APIs and webhooks is high as a stated preference (10 to 11 of 12 rated each very useful). Nobody has yet used them in a live project, so actual use is not measured.
- Website traffic from 30 December 2026 to 1 January 2027: 55 sessions (37 engaged) and 306 page views, with most page views on the Explorer and the home page.

## 2. Hypotheses

| Hypothesis | Evidence | Result |
|---|---|---|
| H1. Developers experience challenges when decoding Soroban contract events. | Survey: 12 of 12 rated the task easy or very easy; 11 of 12 chose "no difficulty" as the hardest part. Interview: raw events are difficult to read without decoding. | **Not supported** by the survey. The single interview gives a contrary view, so the result is mixed. |
| H2. The Schema Registry and Decoder API are useful to developers. | Survey: 10 of 12 rated a shared registry very useful; 5 of 12 already use published schemas. Interview: decoding would save time. | **Supported** (stated usefulness). |
| H3. The NaraLabs Explorer is easy to understand and use. | Usability test: 4 of 4 completed all three tasks without help; no usability issues recorded. Interview: interface described as simple. Survey: 6 of 12 had used the Explorer or API. | **Supported in a small test.** Four testers is a small sample. |
| H4. Event indexing and webhooks could support developer workflows. | Survey: 10 to 11 of 12 rated history API, webhook delivery, and filtered watching very useful. Interview: would help automate monitoring. | **Supported as interest.** Not tested in real use. |

## 3. Usability Findings

- No usability issues were recorded in the four sessions.
- No usability improvements are proposed from this test alone.
- The test covered three tasks. It did not cover sign-up, the API keys page, or the webhook dashboard.

## 4. Developer Feedback

From the survey (12 responses):
- Most respondents are early in their Stellar or Soroban work: 10 of 12 have less than one year.
- Most get events directly from Stellar RPC or Horizon (6 of 12), followed by a third-party indexer or API (4 of 12).
- 5 of 12 already use published event schemas; 4 more would like to.

From the interview (one developer):
- Gets events directly from Stellar RPC.
- Raw events are hard to read without decoding.
- A schema registry and decoder API would save time.
- The Explorer interface is simple to navigate.
- Indexing and webhooks would help automate event monitoring and processing.

## 5. Recommendations for Future Product Development

These are proposals for the team to confirm. They are ordered by the strength of the evidence so far.

1. **Keep the schema registry and decoder at the center.** It has the strongest stated demand in both survey and interview.
2. **Make webhooks and the history API easy to start with.** Interest is high, and the interview linked them to automation.
3. **Test actual use before building more.** The survey measures stated interest. Usage and willingness to pay are not yet measured.
4. **Validate H1 with more developers.** The survey and the interview disagree, and the sample is small and mostly early-career.
5. **Extend usability testing beyond the three core tasks** before the next release, to cover onboarding and the developer dashboard.

## 6. Limits

- Survey: 12 responses, self-selected, drawn from the developer community. Results show stated preference, not measured behavior.
- Usability test: 4 testers, remote, one set of three tasks.
- Interview: one developer. Findings reflect one person's view.
