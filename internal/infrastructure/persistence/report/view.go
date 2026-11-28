package report

import (
	"fmt"

	"gorm.io/gorm"
)

// EffectiveFactViewName 是有效事实视图的物理名。
const EffectiveFactViewName = "v_fact_effective"

// effectiveFactViewSQL 定义 v_fact_effective：报表分析的唯一读入口。
//
// 合并规则分三层，顺序不能颠倒：
//
//  1. 同一个 run 内，同一 (口径, 科目, 期间) 可能被多行命中（主科目 + 「其中项」），
//     取 sort_order 最小的**非空**值——这就是旧实现 matrix.setCurrent 的「先到先得」，
//     保留它才能保证重构前后指标逐字节一致。
//  2. 不同 run 之间按 revision 倒序取第一条。人工重解析只抽到一部分科目时，
//     没被抽到的科目继续从更早的 run 可见，不会被一次局部重解析抹掉；
//     但同一科目只要新 run 给了结论（哪怕结论是「-」），就以新 run 为准，
//     不回退到旧值——旧值已经被新一轮解析否定过了。
//  3. 人工校对值压过一切机器抽取值。这里不能用 coalesce：override 的 value
//     为 NULL 表示「人工确认这里没有数」，coalesce 会把它退回误读出来的旧值。
//
// 只读 succeeded 的 run：失败的 run 可能写了一半，让它参与合并等于把残值漏进指标。
// 占位事实（未映射行的原文数值）不参与指标：它们没有科目，进不了任何公式，
// 留在库里只是为了详情页回显与映射面板取数。
const effectiveFactViewSQL = `create view v_fact_effective as
with ranked as (
    select f.report_id,
           f.kind,
           f.scope,
           f.sort_order,
           f.account_code,
           f.period_id,
           f.value,
           f.raw_value,
           f.raw_text,
           f.null_reason,
           f.origin,
           f.confidence,
           r.revision,
           row_number() over (
               partition by f.report_id, f.scope, f.account_code, f.period_id, r.revision
               order by (f.value is null), f.sort_order
           ) as rank_in_run
    from report_facts f
    join report_parse_runs r on r.id = f.run_id
    where r.status = 'succeeded'
      and f.account_code not like '@row:%'
),
picked as (
    select ranked.*,
           row_number() over (
               partition by report_id, scope, account_code, period_id
               order by revision desc
           ) as rank_overall
    from ranked
    where rank_in_run = 1
)
select p.report_id,
       p.kind,
       p.scope,
       p.sort_order,
       p.account_code,
       p.period_id,
       case when o.report_id is not null then o.value else p.value end as value,
       p.raw_value,
       case when o.report_id is not null then o.raw_text else p.raw_text end as raw_text,
       case when o.report_id is not null then '' else p.null_reason end as null_reason,
       case when o.report_id is not null then 'manual' else p.origin end as origin,
       p.confidence,
       p.revision
from picked p
left join report_fact_overrides o
       on o.report_id = p.report_id
      and o.scope = p.scope
      and o.account_code = p.account_code
      and o.period_id = p.period_id
      and o.confirmed
where p.rank_overall = 1`

// CreateEffectiveFactView 重建有效事实视图。幂等，可在每次启动时调用。
//
// 先 drop 再 create 而不是 create or replace：视图的列集会随里程碑演进，
// create or replace 不允许删列或改列序，要迭代就得手改 drop 语句。
// 两句 DDL 放在一个事务里，读方要么看到旧定义、要么看到新定义，
// 不会撞上「视图存在但不可查」的中间态。
func CreateEffectiveFactView(db *gorm.DB) error {
	if db.Dialector.Name() != "postgres" {
		return nil
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("drop view if exists " + EffectiveFactViewName).Error; err != nil {
			return fmt.Errorf("report: drop view %s: %w", EffectiveFactViewName, err)
		}
		if err := tx.Exec(effectiveFactViewSQL).Error; err != nil {
			return fmt.Errorf("report: create view %s: %w", EffectiveFactViewName, err)
		}
		return nil
	})
}
