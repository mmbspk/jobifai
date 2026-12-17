package domain

// Stable machine identifiers for LLM billing and policy.
const (
	TaskResumeExtract        = "resume_extract"
	TaskJobScoring           = "job_scoring"
	TaskEmploymentEthics     = "employment_ethics"
	TaskResumeTailoring      = "resume_tailoring"
	TaskCoverLetter          = "cover_letter"
	TaskFormAnswer           = "form_answer"
	TaskFormVision           = "form_vision"
	TaskApplicationQuestions = "application_questions"
	TaskSalaryResearch       = "salary_research"
	TaskJobPageReading       = "job_page_reading"
	// TaskBackgroundAnswer answers saved application questions outside an
	// application, on the user's own credits within a daily cap.
	TaskBackgroundAnswer = "background_answer"
)

// LegacyTaskModelKeys are keys stored in general_settings.llm.task_models JSON.
var LegacyTaskModelKeys = []string{
	"scoring", "halal", "tailoring", "cover_letter", "form_filling", "questions", TaskSalaryResearch,
}

// LegacyToStableTask maps legacy settings keys and log labels to stable task IDs.
func LegacyToStableTask(key string) string {
	switch key {
	case "scoring", "evaluate job":
		return TaskJobScoring
	case "halal", "halal check":
		return TaskEmploymentEthics
	case "tailoring", "tailor resume":
		return TaskResumeTailoring
	case "cover_letter", "cover letter":
		return TaskCoverLetter
	case "form_filling", "form question":
		return TaskFormAnswer
	case "identify form fields", "form_vision":
		return TaskFormVision
	case "questions", "answer questions":
		return TaskApplicationQuestions
	case "salary research", "salary_research":
		return TaskSalaryResearch
	case "extract resume", "resume_extract":
		return TaskResumeExtract
	default:
		if key != "" {
			return key
		}
		return "unknown"
	}
}

// StableToLegacyTaskModelKey maps stable task IDs to legacy task_models map keys.
func StableToLegacyTaskModelKey(task string) string {
	switch task {
	case TaskJobScoring:
		return "scoring"
	case TaskEmploymentEthics:
		return "halal"
	case TaskResumeTailoring:
		return "tailoring"
	case TaskCoverLetter:
		return "cover_letter"
	case TaskFormAnswer:
		return "form_filling"
	case TaskFormVision:
		return "form_vision"
	case TaskApplicationQuestions:
		return "questions"
	case TaskSalaryResearch:
		return TaskSalaryResearch
	case TaskResumeExtract:
		return "" // no legacy task_models key
	default:
		return task
	}
}
