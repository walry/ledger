package indicator

import (
	"math"
	"sort"
)

// 指标结果的两种状态。没有值时必须给出 Reason，不允许静默返回 0。
const (
	StatusOK        = "ok"
	StatusUndefined = "undefined"
)

// Operand 是指标求值过程中引用到的底层科目（标准科目）。
//
// 它是「这个数是怎么算出来的」的下钻入口：Value 是该科目换算成元后的原始值，
// Phase 区分本期/期初。StatementID / SortOrder / Label 由应用层在拿到报表行
// 来源后回填，用于定位到三大报表中的具体一行。
type Operand struct {
	Code        string   `json:"code"`
	Name        string   `json:"name,omitempty"`
	Phase       string   `json:"phase,omitempty"` // current / opening
	Value       *float64 `json:"value,omitempty"`
	StatementID string   `json:"statementId,omitempty"`
	SortOrder   int      `json:"sortOrder,omitempty"`
	Label       string   `json:"label,omitempty"`
}

// Result 是单个指标的求值结果。
//
// Value 已经按 Definition.Scale 缩放并四舍五入到 Decimals 位，
// 可以直接展示；Raw 保留未缩放值，供需要再计算的场景使用。
// Operands 记录该指标依赖的全部标准科目及其取值，供「计算过程」下钻。
type Result struct {
	Code       string    `json:"code"`
	Name       string    `json:"name"`
	Category   string    `json:"category"`
	Unit       string    `json:"unit"`
	Value      *float64  `json:"value"`
	Raw        *float64  `json:"raw"`
	Status     string    `json:"status"`
	Reason     string    `json:"reason,omitempty"`
	Missing    []string  `json:"missing,omitempty"`
	Basis      string    `json:"basis,omitempty"`
	Decimals   int       `json:"decimals"`
	Expression string    `json:"expression"`
	Note       string    `json:"note,omitempty"`
	Operands   []Operand `json:"operands,omitempty"`
}

type outcome struct {
	value    *float64
	reason   string
	basis    string
	missing  []string
	operands []Operand
}

type evaluator struct {
	reg   *Registry
	src   Source
	cache map[string]outcome
	stack map[string]bool
}

// Evaluate 计算单个指标。
func (r *Registry) Evaluate(code string, src Source) (Result, bool) {
	def, ok := r.Get(code)
	if !ok {
		return Result{}, false
	}
	e := newEvaluator(r, src)
	return e.result(def), true
}

// EvaluateAll 计算全部可展示指标（辅助指标只参与引用，不单独返回）。
func (r *Registry) EvaluateAll(src Source) []Result {
	e := newEvaluator(r, src)
	defs := r.All()
	out := make([]Result, 0, len(defs))
	for _, def := range defs {
		if def.Hidden {
			continue
		}
		out = append(out, e.result(def))
	}
	return out
}

func newEvaluator(reg *Registry, src Source) *evaluator {
	if src == nil {
		src = emptySource{}
	}
	return &evaluator{
		reg:   reg,
		src:   src,
		cache: make(map[string]outcome, 32),
		stack: make(map[string]bool, 8),
	}
}

func (e *evaluator) result(def *Definition) Result {
	o := e.compute(def.Code)
	res := Result{
		Code:       def.Code,
		Name:       def.Name,
		Category:   def.Category,
		Unit:       def.Unit,
		Raw:        o.value,
		Status:     StatusOK,
		Decimals:   def.Decimals,
		Expression: def.Expression,
		Note:       def.Note,
		Missing:    o.missing,
		Basis:      o.basis,
		Operands:   o.operands,
	}
	if o.value == nil {
		res.Status = StatusUndefined
		res.Reason = o.reason
		if res.Reason == "" {
			res.Reason = ReasonUndefined
		}
		return res
	}
	scaled := *o.value * def.Scale
	if def.Decimals >= 0 {
		scaled = roundTo(scaled, def.Decimals)
	}
	res.Value = &scaled
	return res
}

// compute 计算并缓存某个指标，同时负责指标间引用的环路保护。
func (e *evaluator) compute(code string) outcome {
	if cached, ok := e.cache[code]; ok {
		return cached
	}
	def, ok := e.reg.Get(code)
	if !ok {
		return outcome{reason: ReasonUndefined}
	}
	if e.stack[code] {
		// 注册时已做环检测，这里只是兜底，防止自定义公式热加载时成环
		return outcome{reason: ReasonUndefined}
	}
	e.stack[code] = true
	defer delete(e.stack, code)

	env := &evalEnv{
		source:  e.src,
		missing: make(map[string]struct{}, 8),
		opSeen:  make(map[string]struct{}, 8),
		resolve: e.resolveRef,
	}
	value := evalNode(def.expr, env, PhaseCurrent)

	o := outcome{value: value, reason: env.reason, basis: env.basis, operands: env.ops}
	if len(env.missing) > 0 {
		o.missing = make([]string, 0, len(env.missing))
		for code := range env.missing {
			o.missing = append(o.missing, code)
		}
		sort.Strings(o.missing)
	}
	e.cache[code] = o
	return o
}

// resolveRef 供表达式引用其他指标。子指标缺失时把它的缺失科目与原因带上来，
// 这样顶层指标的「为什么算不出来」能指到根因，而不是笼统的 undefined。
func (e *evaluator) resolveRef(code string, env *evalEnv) *float64 {
	if _, ok := e.reg.Get(code); !ok {
		env.setReason(ReasonUndefined)
		return nil
	}
	o := e.compute(code)
	if o.value == nil {
		if o.reason != "" {
			env.setReason(o.reason)
		}
		for _, m := range o.missing {
			env.addMissing(m)
		}
		return nil
	}
	if o.basis != "" && env.basis == "" {
		env.basis = o.basis
	}
	// 把子指标依赖的科目一并带上来，让顶层指标的下钻能看到完整计算链。
	for _, op := range o.operands {
		env.recordOperand(op.Code, op.Phase, op.Value)
	}
	return o.value
}

func roundTo(v float64, decimals int) float64 {
	scale := math.Pow(10, float64(decimals))
	return math.Round(v*scale) / scale
}

// emptySource 在无数据时保证求值过程不会 panic，所有指标统一返回 undefined。
type emptySource struct{}

func (emptySource) Value(string, Phase) *float64 { return nil }
func (emptySource) Has(string) bool              { return false }
